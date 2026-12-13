package main

import (
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"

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
	migrate.AddCommand(
		&cobra.Command{Use: "up", Short: "Apply pending migrations, then set each process login whose MIGRATE_<PROCESS>_PASSWORD is set", Args: cobra.NoArgs, RunE: withDB(up(processLogins()))},
		&cobra.Command{Use: "roles", Short: "Create the process roles a restored database grants its tables to, keeping those that exist", Args: cobra.NoArgs, RunE: withDB(createRoles)},
		confirmed(&cobra.Command{Use: "down", Short: "Revert the latest migration"}, down),
		confirmed(&cobra.Command{Use: "reset", Short: "Revert every migration and reapply them"}, resetMigrations),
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

func up(logins []login) func(context.Context, func(string, ...any), *postgres.DB) error {
	return func(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
		applied, err := db.Up(ctx)
		if err := printApplied(printf, applied, err); err != nil {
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

func resetMigrations(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
	applied, err := db.Reset(ctx)
	return printApplied(printf, applied, err)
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
