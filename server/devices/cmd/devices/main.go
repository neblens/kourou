package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	otelsetup "github.com/neblens/kourou/server/common/telemetry"
	"github.com/neblens/kourou/server/devices"
)

const defaultPort = "3101"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := otelsetup.Run(ctx, otelsetup.Config{
		Service:         "kourou-devices",
		LogLevelSetting: "DEVICES_LOG_LEVEL",
		LogLevel:        os.Getenv("DEVICES_LOG_LEVEL"),
		LogsExporter:    os.Getenv("OTEL_LOGS_EXPORTER"),
		TracesExporter:  os.Getenv("OTEL_TRACES_EXPORTER"),
		OTLPProtocols: map[string]string{
			"OTEL_EXPORTER_OTLP_PROTOCOL":        os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL"),
			"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":   os.Getenv("OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"),
			"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": os.Getenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"),
		},
		Stdout: os.Stdout,
	}, func(ctx context.Context, providers otelsetup.Providers) error {
		if len(os.Args) > 1 {
			return fmt.Errorf("devices takes no arguments, got %q", os.Args[1:])
		}
		return serve(ctx, providers)
	})
	stop()
	os.Exit(code)
}

func serve(ctx context.Context, providers otelsetup.Providers) error {
	db, err := postgres.OpenMigrated(ctx, os.Getenv("DEVICES_DATABASE_URL"), postgres.Devices)
	if err != nil {
		return err
	}
	defer db.Close()
	store, err := storage.OpenReader(storage.Config{
		Driver: os.Getenv("DEVICES_STORAGE_DRIVER"),
		S3: s3.Config{
			Endpoint:        os.Getenv("DEVICES_S3_ENDPOINT"),
			Region:          os.Getenv("DEVICES_S3_REGION"),
			Bucket:          os.Getenv("DEVICES_S3_BUCKET"),
			AccessKeyID:     os.Getenv("DEVICES_S3_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("DEVICES_S3_SECRET_ACCESS_KEY"),
		},
		Dir:  os.Getenv("DEVICES_STORAGE_DIR"),
		Logs: providers.Logs,
	})
	if err != nil {
		return err
	}
	server, err := devices.New(devices.Config{
		Addr:                  ":" + cmp.Or(os.Getenv("DEVICES_PORT"), defaultPort),
		LinkPublicKeyFile:     os.Getenv("DEVICES_LINK_PUBLIC_KEY"),
		TrustedProxies:        os.Getenv("DEVICES_TRUSTED_PROXIES"),
		RateLimitIP:           os.Getenv("DEVICES_RATE_LIMIT_IP"),
		Downloads:             db.Downloads(),
		ActiveServiceAccounts: db.ActiveServiceAccounts(),
		Storage:               store,
		Logs:                  providers.Logs,
		Traces:                providers.Traces,
	})
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
