package main

import (
	"cmp"
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/server/api"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/migrate"
	otelsetup "github.com/neblens/kourou/server/common/telemetry"
)

const defaultPort = "3100"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := otelsetup.Run(ctx, otelsetup.Config{
		Service:        "kourou-api",
		LogLevel:       os.Getenv("LOG_LEVEL"),
		LogsExporter:   os.Getenv("OTEL_LOGS_EXPORTER"),
		TracesExporter: os.Getenv("OTEL_TRACES_EXPORTER"),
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
		Use:           "api",
		Short:         "Serve the API",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          func(cmd *cobra.Command, _ []string) error { return serve(cmd.Context(), providers) },
	}
	root.AddCommand(migrate.Command(postgres.API))
	return root
}

func serve(ctx context.Context, providers otelsetup.Providers) error {
	db, err := postgres.OpenMigrated(ctx, os.Getenv("DATABASE_URL"), postgres.API)
	if err != nil {
		return err
	}
	defer db.Close()
	store, err := storage.Open(ctx, storage.Config{
		Driver: os.Getenv("STORAGE_DRIVER"),
		S3: s3.Config{
			Endpoint:        os.Getenv("S3_ENDPOINT"),
			Region:          os.Getenv("S3_REGION"),
			Bucket:          os.Getenv("S3_BUCKET"),
			AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
		},
		Dir:  os.Getenv("STORAGE_DIR"),
		Logs: providers.Logs,
	})
	if err != nil {
		return err
	}
	server, err := api.New(api.Config{
		Addr:                ":" + cmp.Or(os.Getenv("PORT"), defaultPort),
		LinkKey:             os.Getenv("LINK_KEY"),
		MaxFileSize:         os.Getenv("MAX_FILE_SIZE"),
		TrustedProxies:      os.Getenv("TRUSTED_PROXIES"),
		WebhookAllowedCIDRs: os.Getenv("WEBHOOK_ALLOWED_CIDRS"),
		RateLimits: api.RateLimits{
			IP:       os.Getenv("RATE_LIMIT_IP"),
			Read:     os.Getenv("RATE_LIMIT_READ"),
			Write:    os.Getenv("RATE_LIMIT_WRITE"),
			Transfer: os.Getenv("RATE_LIMIT_TRANSFER"),
			Link:     os.Getenv("RATE_LIMIT_LINK"),
		},
		ServiceAccounts: db.Authenticator(),
		Models:          db.Models(providers.Logs),
		Storage:         store,
		Jobs:            db.Jobs(),
		Subscriptions:   db.Subscriptions(),
		Logs:            providers.Logs,
		Traces:          providers.Traces,
	})
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
