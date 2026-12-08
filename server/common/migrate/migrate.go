package migrate

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/server/common/driver/postgres"
)

// Command applies or reverts one service's migrations only, so each service upgrades on its own.
func Command(s postgres.Service) *cobra.Command {
	migrate := &cobra.Command{
		Use:   "migrate",
		Short: "Apply or revert the " + s.Schema + " schema's migrations on DATABASE_URL",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.PrintErr(cmd.UsageString())
			return errors.New("migrate needs a subcommand: up, down or reset")
		},
	}
	var yes bool
	reset := &cobra.Command{
		Use:   "reset",
		Short: "Revert every migration and reapply them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return errors.New("reset drops every table of the " + s.Schema + " schema and its data: confirm with --yes")
			}
			return withDB(s, resetMigrations)(cmd, args)
		},
	}
	reset.Flags().BoolVar(&yes, "yes", false, "confirm dropping every table of the "+s.Schema+" schema and its data")
	migrate.AddCommand(
		&cobra.Command{Use: "up", Short: "Apply pending migrations", Args: cobra.NoArgs, RunE: withDB(s, up)},
		&cobra.Command{Use: "down", Short: "Revert the latest migration", Args: cobra.NoArgs, RunE: withDB(s, down)},
		reset,
	)
	return migrate
}

func withDB(s postgres.Service, step func(context.Context, *postgres.DB, postgres.Service) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		db, err := postgres.Open(cmd.Context(), os.Getenv("DATABASE_URL"), "")
		if err != nil {
			return err
		}
		defer db.Close()
		return step(cmd.Context(), db, s)
	}
}

func up(ctx context.Context, db *postgres.DB, s postgres.Service) error {
	applied, err := db.Up(ctx, s)
	return logApplied(s, applied, err)
}

func resetMigrations(ctx context.Context, db *postgres.DB, s postgres.Service) error {
	applied, err := db.Reset(ctx, s)
	return logApplied(s, applied, err)
}

func logApplied(s postgres.Service, applied []string, err error) error {
	for _, name := range applied {
		slog.Info("migration applied", "schema", s.Schema, "migration", name)
	}
	if err != nil {
		return err
	}
	if len(applied) == 0 {
		slog.Info("no pending migration")
	}
	return nil
}

func down(ctx context.Context, db *postgres.DB, s postgres.Service) error {
	reverted, err := db.Down(ctx, s)
	if err != nil {
		return err
	}
	if reverted == "" {
		slog.Info("no migration to revert")
		return nil
	}
	slog.Info("migration reverted", "schema", s.Schema, "migration", reverted)
	return nil
}
