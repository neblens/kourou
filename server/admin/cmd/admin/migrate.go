package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/server/common/driver/keys"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/postgres"
)

func migrateCommand(releases string) *cobra.Command {
	migrate := &cobra.Command{
		Use:   "migrate",
		Short: "Apply or revert Kourou's migrations, for its admin and api schemas, or create its process roles, on MIGRATE_DATABASE_URL",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.PrintErr(cmd.UsageString())
			return errors.New("migrate needs a subcommand: up, roles, down or reset")
		},
	}
	migrate.AddCommand(
		&cobra.Command{
			Use:   "up",
			Short: "Apply pending migrations and key service grants, encrypt the subscription secrets and storage location credentials stored in plaintext, then set each process login whose MIGRATE_<PROCESS>_PASSWORD is set",
			Args:  cobra.NoArgs,
			RunE:  withDB(up(processLogins(), masterKeyConfig())),
		},
		&cobra.Command{Use: "roles", Short: "Create the process roles a restored database grants its tables to, keeping those that exist", Args: cobra.NoArgs, RunE: withDB(createRoles)},
		downCommand(releases),
		confirmed(&cobra.Command{Use: "reset", Short: "Revert every migration and reapply them"}, resetMigrations(masterKeyConfig())),
	)
	return migrate
}

func confirmed(cmd *cobra.Command, step func(context.Context, func(string, ...any), *postgres.DB) error) *cobra.Command {
	var yes bool
	cmd.Args = cobra.NoArgs
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if !yes {
			return errors.New(cmd.Name() + " drops tables of Kourou's admin and api schemas and their data: confirm with --yes")
		}
		return withDB(step)(cmd, args)
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm dropping tables of Kourou's admin and api schemas and their data")
	return cmd
}

func withDB(step func(context.Context, func(string, ...any), *postgres.DB) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		db, err := postgres.Open(cmd.Context(), os.Getenv("MIGRATE_DATABASE_URL"), "")
		if err != nil {
			return err
		}
		defer db.Close()
		return step(cmd.Context(), cmd.Printf, db)
	}
}

type login struct{ name, role, password string }

func grantsAppliedByHand() (bool, error) {
	value := os.Getenv("MIGRATE_MASTER_KEY_GRANTS_APPLIED")
	if value == "" {
		return false, nil
	}
	applied, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("MIGRATE_MASTER_KEY_GRANTS_APPLIED is %q: use true or false", value)
	}
	return applied, nil
}

func grant(masterKey keys.Config, printf func(string, ...any)) (postgres.Grant, error) {
	grantsApplied, err := grantsAppliedByHand()
	if err != nil || masterKey.Driver == "" {
		return nil, err
	}
	return func(ctx context.Context, templates map[string]string) error {
		policies, err := transit.Policies(masterKey.Transit, templates)
		if err != nil {
			return err
		}
		if grantsApplied {
			printf("key service grants recorded as applied by hand, unchecked: your key service must hold these policies%s\n", describe(policies, masterKey.Transit.Namespace))
			return nil
		}
		if masterKey.Transit.Token == "" {
			return errors.New("key service grants are pending: rerun with MIGRATE_MASTER_KEY_TOKEN set to an admin token, or with MIGRATE_MASTER_KEY_GRANTS_APPLIED=true once these policies are applied by hand" + describe(policies, masterKey.Transit.Namespace))
		}
		return transit.WritePolicies(ctx, masterKey.Transit, policies)
	}, nil
}

func describe(policies map[string]string, namespace string) string {
	in := ""
	if namespace != "" {
		in = " in namespace " + namespace
	}
	var text strings.Builder
	for _, name := range slices.Sorted(maps.Keys(policies)) {
		fmt.Fprintf(&text, "\n\npolicy %s%s:\n%s", name, in, policies[name])
	}
	return text.String()
}

func encryptSecrets(ctx context.Context, printf func(string, ...any), db *postgres.DB, masterKey keys.Config) error {
	if masterKey.Driver == "" {
		return nil
	}
	secrets, err := db.PlaintextSecrets(ctx)
	if err != nil {
		return err
	}
	locations, err := db.PlaintextLocations(ctx)
	if err != nil {
		return err
	}
	var found []string
	if len(secrets) > 0 {
		found = append(found, fmt.Sprintf("%d subscription secrets", len(secrets)))
	}
	if len(locations) > 0 {
		found = append(found, fmt.Sprintf("the credentials of %d storage locations", len(locations)))
	}
	if len(found) == 0 {
		return nil
	}
	if masterKey.Transit.Token == "" {
		return fmt.Errorf("%s are stored in plaintext: rerun with MIGRATE_MASTER_KEY_TOKEN", strings.Join(found, " and "))
	}
	k, err := keys.Open(ctx, masterKey)
	if err != nil {
		return err
	}
	if err := db.WrapSecrets(ctx, secrets, k.Wrap); err != nil {
		return fmt.Errorf("master key: encrypt subscription secrets: %w", err)
	}
	if len(secrets) > 0 {
		printf("subscription secrets encrypted: %d\n", len(secrets))
	}
	if err := db.WrapLocations(ctx, locations, k.Wrap); err != nil {
		return fmt.Errorf("master key: encrypt storage location credentials: %w", err)
	}
	if len(locations) > 0 {
		printf("storage locations encrypted: %d\n", len(locations))
	}
	return nil
}

func up(logins []login, masterKey keys.Config) func(context.Context, func(string, ...any), *postgres.DB) error {
	return func(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
		grants, err := grant(masterKey, printf)
		if err != nil {
			return err
		}
		applied, err := db.Up(ctx, grants)
		if err := printApplied(printf, applied, err); err != nil {
			return err
		}
		if err := encryptSecrets(ctx, printf, db, masterKey); err != nil {
			return err
		}
		for _, l := range logins {
			if l.password == "" {
				continue
			}
			if err := db.SetLogin(ctx, l.name, l.role, l.password); err != nil {
				return err
			}
			printf("login set: %s\n", l.name)
		}
		return nil
	}
}

func processLogins() []login {
	return []login{
		{"kourou_api_login", postgres.APIRole, os.Getenv("MIGRATE_API_PASSWORD")},
		{"kourou_devices_login", postgres.DevicesRole, os.Getenv("MIGRATE_DEVICES_PASSWORD")},
		{"kourou_admin_login", postgres.AdminRole, os.Getenv("MIGRATE_ADMIN_PASSWORD")},
	}
}

func createRoles(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
	if err := db.CreateRoles(ctx); err != nil {
		return err
	}
	printf("process roles ready\n")
	return nil
}

func resetMigrations(masterKey keys.Config) func(context.Context, func(string, ...any), *postgres.DB) error {
	return func(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
		grants, err := grant(masterKey, printf)
		if err != nil {
			return err
		}
		applied, err := db.Reset(ctx, grants)
		return printApplied(printf, applied, err)
	}
}

func printApplied(printf func(string, ...any), applied []string, err error) error {
	for _, name := range applied {
		printf("migration applied: %s\n", name)
	}
	if err != nil {
		return err
	}
	if len(applied) == 0 {
		printf("no pending migration\n")
	}
	return nil
}

func downCommand(releases string) *cobra.Command {
	var to string
	cmd := &cobra.Command{Use: "down", Short: "Revert the latest migration, or with --to every migration a release does not have"}
	cmd.Flags().StringVar(&to, "to", "", "`release` to go back to, such as v0.1.1, reverting every migration it does not have")
	return confirmed(cmd, func(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
		if cmd.Flags().Changed("to") {
			return downTo(ctx, printf, db, releases, to)
		}
		return down(ctx, printf, db)
	})
}

func releaseVersion(releases, release string) (string, error) {
	if releases == "" {
		return "", errors.New("this is a development build, which knows no release")
	}
	var known []string
	for entry := range strings.SplitSeq(releases, ",") {
		name, version, _ := strings.Cut(entry, "=")
		if name == release {
			return version, nil
		}
		known = append(known, name)
	}
	return "", fmt.Errorf("release %q is unknown to this build, which knows %s", release, strings.Join(known, ", "))
}

func downTo(ctx context.Context, printf func(string, ...any), db *postgres.DB, releases, release string) error {
	version, err := releaseVersion(releases, release)
	if err != nil {
		return err
	}
	reverted, err := db.DownTo(ctx, version)
	return printReverted(printf, reverted, err)
}

func down(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
	reverted, err := db.Down(ctx)
	if reverted == "" {
		return printReverted(printf, nil, err)
	}
	return printReverted(printf, []string{reverted}, err)
}

func printReverted(printf func(string, ...any), reverted []string, err error) error {
	if err != nil {
		return err
	}
	for _, name := range reverted {
		printf("migration reverted: %s\n", name)
	}
	if len(reverted) == 0 {
		printf("no migration to revert\n")
	}
	return nil
}
