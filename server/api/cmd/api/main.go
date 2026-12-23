package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/api"
	"github.com/neblens/kourou/server/common/driver/keys"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	otelsetup "github.com/neblens/kourou/server/common/telemetry"
)

const defaultPort = "3100"

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := otelsetup.Run(ctx, otelsetup.Config{
		Service:         "kourou-api",
		LogLevelSetting: "API_LOG_LEVEL",
		LogLevel:        os.Getenv("API_LOG_LEVEL"),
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
		Use:           "api",
		Short:         "Serve the API",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          func(cmd *cobra.Command, _ []string) error { return serve(cmd.Context(), providers) },
	}
	return root
}

func serve(ctx context.Context, providers otelsetup.Providers) error {
	// TODO: drop once installs set before the rename have upgraded
	if os.Getenv("API_MAX_FILE_SIZE") != "" {
		return fmt.Errorf("API_MAX_FILE_SIZE was renamed API_DEFAULT_MAX_FILE_SIZE: rename it in your configuration")
	}
	maxPendingNotifications, err := organization.ParseDefaultPendingNotifications(os.Getenv("API_DEFAULT_MAX_PENDING_NOTIFICATIONS"))
	if err != nil {
		return fmt.Errorf("API_DEFAULT_MAX_PENDING_NOTIFICATIONS: %w", err)
	}
	db, err := postgres.OpenMigrated(ctx, os.Getenv("API_DATABASE_URL"), postgres.APIRole, os.Getenv("API_MASTER_KEY_DRIVER") != "")
	if err != nil {
		return err
	}
	defer db.Close()
	storageConfig := storage.Config{
		Driver: os.Getenv("API_STORAGE_DRIVER"),
		S3: s3.Config{
			Endpoint:        os.Getenv("API_S3_ENDPOINT"),
			Region:          os.Getenv("API_S3_REGION"),
			Bucket:          os.Getenv("API_S3_BUCKET"),
			AccessKeyID:     os.Getenv("API_S3_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("API_S3_SECRET_ACCESS_KEY"),
		},
		Dir:  os.Getenv("API_STORAGE_DIR"),
		Logs: providers.Logs,
	}
	store, err := storage.Open(ctx, storageConfig)
	if err != nil {
		return err
	}
	masterKey, err := keys.Open(ctx, keys.Config{
		Driver:  os.Getenv("API_MASTER_KEY_DRIVER"),
		Transit: transit.Config{URL: os.Getenv("API_MASTER_KEY_URL"), Name: os.Getenv("API_MASTER_KEY_NAME"), Token: os.Getenv("API_MASTER_KEY_TOKEN")},
	})
	if err != nil {
		return err
	}
	if masterKey == nil {
		wrapped, err := db.HasWrappedKeys(ctx)
		if err != nil {
			return err
		}
		if wrapped {
			return errors.New("master key: encrypted builds, subscription secrets or storage location credentials are stored, and without a master key new ones would be stored in plaintext: set API_MASTER_KEY_DRIVER")
		}
	}
	host, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("name the instance: %w", err)
	}
	checkLocations := storage.NewLocationCheck(db.StorageLocationNames, db.APIPlaces(), masterKey)
	stopHeartbeat := install.Heartbeat(ctx, providers.Logs, db.Recorder(), install.Instance{Process: "api", Instance: host, Version: version, Config: install.Config("API_", os.Environ())}, masterKey, checkLocations)
	defer stopHeartbeat()
	server, err := api.New(api.Config{
		Addr:                ":" + cmp.Or(os.Getenv("API_PORT"), defaultPort),
		LinkSigningKeyFile:  os.Getenv("API_LINK_SIGNING_KEY"),
		DevicesURL:          os.Getenv("API_DEVICES_URL"),
		MaxFileSize:         os.Getenv("API_DEFAULT_MAX_FILE_SIZE"),
		TrustedProxies:      os.Getenv("API_TRUSTED_PROXIES"),
		UploadOrigins:       os.Getenv("API_UPLOAD_ORIGINS"),
		WebhookAllowedCIDRs: os.Getenv("API_WEBHOOK_ALLOWED_CIDRS"),
		WebhookHTTPCIDRs:    os.Getenv("API_WEBHOOK_HTTP_CIDRS"),
		RateLimits: api.RateLimits{
			IP:       os.Getenv("API_RATE_LIMIT_IP"),
			Read:     os.Getenv("API_RATE_LIMIT_READ"),
			Write:    os.Getenv("API_RATE_LIMIT_WRITE"),
			Transfer: os.Getenv("API_RATE_LIMIT_TRANSFER"),
			Link:     os.Getenv("API_RATE_LIMIT_LINK"),
			Chunk:    os.Getenv("API_RATE_LIMIT_CHUNK"),
		},
		Budgets:               db.RateBudgets(),
		ServiceAccounts:       db.Authenticator(),
		ActiveServiceAccounts: db.ActiveServiceAccounts(),
		Models:                db.Models(providers.Logs, maxPendingNotifications),
		Storage:               storage.NewResolver(store, db.APIPlaces(), masterKey),
		DefaultRegion:         storageConfig.Region(),
		Keys:                  masterKey,
		Jobs:                  db.Jobs(),
		Subscriptions:         db.Subscriptions(maxPendingNotifications),
		Logs:                  providers.Logs,
		Traces:                providers.Traces,
	})
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
