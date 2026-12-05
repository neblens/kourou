package main

import (
	"cmp"
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/neblens/kourou/server/admin"
	"github.com/neblens/kourou/server/common/driver/postgres"
)

const defaultPort = "3101"

func main() {
	if err := run(); err != nil {
		slog.Error("admin stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := postgres.OpenMigrated(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	server, err := admin.New(admin.Config{
		Addr:            ":" + cmp.Or(os.Getenv("ADMIN_PORT"), defaultPort),
		CertFile:        os.Getenv("ADMIN_TLS_CERT"),
		KeyFile:         os.Getenv("ADMIN_TLS_KEY"),
		ClientCAFile:    os.Getenv("ADMIN_CLIENT_CA"),
		MaxArchiveSize:  os.Getenv("MAX_ARCHIVE_SIZE"),
		Organisations:   db.Organisations(),
		ServiceAccounts: db.ServiceAccounts(),
	})
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
