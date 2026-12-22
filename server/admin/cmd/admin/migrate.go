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

	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/server/common/driver/keys"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/postgres"
)

func migrateCommand() *cobra.Command {
	migrate := &cobra.Command{
		Use:   "migrate",
		Short: "Apply or revert Kourou's migrations, for its admin and api schemas, or create its process roles, on MIGRATE_DATABASE_URL",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.PrintErr(cmd.UsageString())
			return errors.New("migrate needs a subcommand: up, roles, down or reset")
		},
	}
	upCommand := &cobra.Command{
		Use:   "up",
		Short: "Apply pending migrations and key service grants, encrypt the subscription secrets stored in plaintext, then set each process login whose MIGRATE_<PROCESS>_PASSWORD is set",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			grantsApplied, err := grantsAppliedByHand()
			if err != nil {
				return err
			}
			return withDB(up(processLogins(), masterKeyConfig(), grantsApplied))(cmd, args)
		},
	}
	migrate.AddCommand(
		upCommand,
		&cobra.Command{Use: "roles", Short: "Create the process roles a restored database grants its tables to, keeping those that exist", Args: cobra.NoArgs, RunE: withDB(createRoles)},
		confirmed(&cobra.Command{Use: "down", Short: "Revert the latest migration"}, down),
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

func grant(masterKey keys.Config, grantsApplied bool, printf func(string, ...any)) postgres.Grant {
	if masterKey.Driver == "" {
		return nil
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
	}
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
	subscriptions := db.Subscriptions(organization.MinPendingNotifications)
	plaintext, err := subscriptions.PlaintextSecrets(ctx)
	if err != nil || len(plaintext) == 0 {
		return err
	}
	if masterKey.Transit.Token == "" {
		return fmt.Errorf("%d subscription secrets are stored in plaintext: rerun with MIGRATE_MASTER_KEY_TOKEN", len(plaintext))
	}
	k, err := keys.Open(ctx, masterKey)
	if err != nil {
		return err
	}
	if err := subscription.EncryptSecrets(ctx, subscriptions, k); err != nil {
		return fmt.Errorf("master key: encrypt subscription secrets: %w", err)
	}
	printf("subscription secrets encrypted: %d\n", len(plaintext))
	return nil
}

func up(logins []login, masterKey keys.Config, grantsApplied bool) func(context.Context, func(string, ...any), *postgres.DB) error {
	return func(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
		applied, err := db.Up(ctx, grant(masterKey, grantsApplied, printf))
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
		grantsApplied, err := grantsAppliedByHand()
		if err != nil {
			return err
		}
		applied, err := db.Reset(ctx, grant(masterKey, grantsApplied, printf))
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

func down(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
	reverted, err := db.Down(ctx)
	if err != nil {
		return err
	}
	if reverted == "" {
		printf("no migration to revert\n")
		return nil
	}
	printf("migration reverted: %s\n", reverted)
	return nil
}
