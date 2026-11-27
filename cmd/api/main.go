package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/neblens/kourou/api"
	"github.com/neblens/kourou/driver/postgres"
	"github.com/neblens/kourou/driver/storage"
	"github.com/neblens/kourou/driver/storage/s3"
)

const defaultPort = "3100"

func main() {
	if err := run(); err != nil {
		slog.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := postgres.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	pending, err := db.Pending(ctx)
	if err != nil {
		return err
	}
	if pending {
		return errors.New("migrations are pending: run migrate first")
	}
	store, err := storage.Open(ctx, storage.Config{
		Driver: os.Getenv("STORAGE_DRIVER"),
		S3: s3.Config{
			Endpoint:        os.Getenv("S3_ENDPOINT"),
			Region:          os.Getenv("S3_REGION"),
			Bucket:          os.Getenv("S3_BUCKET"),
			AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
		},
		Dir: os.Getenv("STORAGE_DIR"),
	})
	if err != nil {
		return err
	}
	server, err := api.New(api.Config{
		Addr:            ":" + cmp.Or(os.Getenv("PORT"), defaultPort),
		AdminKey:        os.Getenv("ADMIN_KEY"),
		MaxArchiveSize:  os.Getenv("MAX_ARCHIVE_SIZE"),
		Organisations:   db.Organisations(),
		ServiceAccounts: db.ServiceAccounts(),
		Models:          db.Models(),
		Storage:         store,
		Jobs:            db.Jobs(),
	})
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
