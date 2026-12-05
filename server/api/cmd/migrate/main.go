package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/neblens/kourou/server/common/driver/postgres"
)

func main() {
	if err := run(); err != nil {
		slog.Error("migrate failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	command := strings.Join(os.Args[1:], " ")
	if !slices.Contains([]string{"up", "down", "reset --yes"}, command) {
		return errors.New("usage: migrate up|down|reset --yes")
	}
	ctx := context.Background()
	db, err := postgres.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()

	if command == "down" {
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

	apply := db.Up
	if command == "reset --yes" {
		apply = db.Reset
	}
	applied, err := apply(ctx)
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
