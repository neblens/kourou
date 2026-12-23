package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/server/admin"
	"github.com/neblens/kourou/server/common/driver/keys"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	otelsetup "github.com/neblens/kourou/server/common/telemetry"
)

const defaultPort = "3102"

var (
	version  = "dev"
	releases string
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := otelsetup.Run(ctx, otelsetup.Config{
		Service:         "kourou-admin",
		LogLevelSetting: "ADMIN_LOG_LEVEL",
		LogLevel:        os.Getenv("ADMIN_LOG_LEVEL"),
		LogsExporter:    os.Getenv("OTEL_LOGS_EXPORTER"),
		TracesExporter:  os.Getenv("OTEL_TRACES_EXPORTER"),
		OTLPProtocols: map[string]string{
			"OTEL_EXPORTER_OTLP_PROTOCOL":        os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL"),
			"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":   os.Getenv("OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"),
			"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": os.Getenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"),
		},
		Stdout: os.Stdout,
	}, func(ctx context.Context, providers otelsetup.Providers) error {
		return newRootCommand(providers).ExecuteContext(ctx)
	})
	stop()
	os.Exit(code)
}

func newRootCommand(providers otelsetup.Providers) *cobra.Command {
	root := &cobra.Command{
		Use:           "admin",
		Short:         "Serve the admin API",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          func(cmd *cobra.Command, _ []string) error { return serve(cmd.Context(), providers) },
	}
	root.AddCommand(migrateCommand(releases), masterKeyCommand())
	return root
}

func serve(ctx context.Context, providers otelsetup.Providers) error {
	db, err := postgres.OpenMigrated(ctx, os.Getenv("ADMIN_DATABASE_URL"), postgres.AdminRole, os.Getenv("ADMIN_MASTER_KEY_DRIVER") != "")
	if err != nil {
		return err
	}
	defer db.Close()
	masterKey, err := keys.New(keys.Config{
		Driver:  os.Getenv("ADMIN_MASTER_KEY_DRIVER"),
		Transit: transit.Config{URL: os.Getenv("ADMIN_MASTER_KEY_URL"), Name: os.Getenv("ADMIN_MASTER_KEY_NAME"), Token: os.Getenv("ADMIN_MASTER_KEY_TOKEN")},
	})
	if err != nil {
		return err
	}
	host, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("name the instance: %w", err)
	}
	stopHeartbeat := install.Heartbeat(ctx, providers.Logs, db.Recorder(), install.Instance{Process: "admin", Instance: host, Version: version, Config: install.Config("ADMIN_", os.Environ())}, masterKey, nil)
	defer stopHeartbeat()
	server, err := admin.New(admin.Config{
		Addr:            ":" + cmp.Or(os.Getenv("ADMIN_PORT"), defaultPort),
		CertFile:        os.Getenv("ADMIN_TLS_CERT"),
		KeyFile:         os.Getenv("ADMIN_TLS_KEY"),
		ClientCAFile:    os.Getenv("ADMIN_CLIENT_CA"),
		Organizations:   db.Organizations(),
		ServiceAccounts: db.ServiceAccounts(),
		Operators:       db.Operators(),
		Install:         db.Install(),
		Locations:       db.Locations(),
		Keys:            masterKey,
		Storage:         storageCheck(providers.Logs),
		Version:         version,
		RateLimits: admin.RateLimits{
			Read:  os.Getenv("ADMIN_RATE_LIMIT_READ"),
			Write: os.Getenv("ADMIN_RATE_LIMIT_WRITE"),
		},
		Logs:   providers.Logs,
		Traces: providers.Traces,
	})
	if err != nil {
		return err
	}
	return server.Run(ctx)
}

func storageCheck(logs log.LoggerProvider) func(context.Context) error {
	driver := os.Getenv("ADMIN_STORAGE_DRIVER")
	if driver == "" {
		return nil
	}
	cfg := storage.Config{
		Driver: driver,
		S3: s3.Config{
			Endpoint:        os.Getenv("ADMIN_S3_ENDPOINT"),
			Region:          os.Getenv("ADMIN_S3_REGION"),
			Bucket:          os.Getenv("ADMIN_S3_BUCKET"),
			AccessKeyID:     os.Getenv("ADMIN_S3_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("ADMIN_S3_SECRET_ACCESS_KEY"),
		},
		Dir:  os.Getenv("ADMIN_STORAGE_DIR"),
		Logs: logs,
	}
	return storage.NewCheck(cfg)
}
