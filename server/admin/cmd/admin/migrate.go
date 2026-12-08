package main

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/server/common/driver/postgres"
)

func newMigrateCommand() *cobra.Command {
	migrate := &cobra.Command{
		Use:   "migrate",
		Short: "Apply or revert the migrations on DATABASE_URL",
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
				return errors.New("reset drops every Kourou table and its data: confirm with --yes")
			}
			return withDB(resetMigrations)(cmd, args)
		},
	}
	reset.Flags().BoolVar(&yes, "yes", false, "confirm dropping every Kourou table and its data")
	migrate.AddCommand(
		&cobra.Command{Use: "up", Short: "Apply pending migrations", Args: cobra.NoArgs, RunE: withDB(up)},
		&cobra.Command{Use: "down", Short: "Revert the latest migration", Args: cobra.NoArgs, RunE: withDB(down)},
		reset,
	)
	return migrate
}

func withDB(step func(context.Context, *postgres.DB) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		db, err := postgres.Open(cmd.Context(), os.Getenv("DATABASE_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		return step(cmd.Context(), db)
	}
}

func up(ctx context.Context, db *postgres.DB) error {
	return logApplied(db.Up(ctx))
}

func resetMigrations(ctx context.Context, db *postgres.DB) error {
	return logApplied(db.Reset(ctx))
}

func logApplied(applied []string, err error) error {
	for _, name := range applied {
		slog.Info("migration applied", "migration", name)
	}
	if err != nil {
		return err
	}
	if len(applied) == 0 {
		slog.Info("no pending migration")
	}
	return nil
}

func down(ctx context.Context, db *postgres.DB) error {
	reverted, err := db.Down(ctx)
	if err != nil {
		return err
	}
	if reverted == "" {
		slog.Info("no migration to revert")
		return nil
	}
	slog.Info("migration reverted", "migration", reverted)
	return nil
}
