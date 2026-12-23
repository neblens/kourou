package install

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/telemetry"
)

const (
	scope         = "github.com/neblens/kourou/core/domain/install"
	masked        = "masked"
	forgetTimeout = 5 * time.Second
)

var shown = []string{
	"API_PORT", "API_LOG_LEVEL", "API_DEVICES_URL", "API_DEFAULT_MAX_FILE_SIZE", "API_DEFAULT_MAX_PENDING_NOTIFICATIONS",
	"API_RATE_LIMIT_IP", "API_RATE_LIMIT_READ", "API_RATE_LIMIT_WRITE", "API_RATE_LIMIT_TRANSFER", "API_RATE_LIMIT_LINK", "API_RATE_LIMIT_CHUNK",
	"API_STORAGE_DRIVER", "API_STORAGE_DIR", "API_S3_ENDPOINT", "API_S3_REGION", "API_S3_BUCKET",
	"API_TRUSTED_PROXIES", "API_UPLOAD_ORIGINS", "API_WEBHOOK_ALLOWED_CIDRS", "API_WEBHOOK_HTTP_CIDRS", "API_MASTER_KEY_DRIVER", "API_MASTER_KEY_URL", "API_MASTER_KEY_NAME",
	"DEVICES_PORT", "DEVICES_LOG_LEVEL", "DEVICES_RATE_LIMIT_IP",
	"DEVICES_STORAGE_DRIVER", "DEVICES_STORAGE_DIR", "DEVICES_S3_ENDPOINT", "DEVICES_S3_REGION", "DEVICES_S3_BUCKET", "DEVICES_TRUSTED_PROXIES",
	"DEVICES_MASTER_KEY_DRIVER", "DEVICES_MASTER_KEY_URL", "DEVICES_MASTER_KEY_NAME",
	"ADMIN_PORT", "ADMIN_LOG_LEVEL", "ADMIN_RATE_LIMIT_READ", "ADMIN_RATE_LIMIT_WRITE",
	"ADMIN_STORAGE_DRIVER", "ADMIN_STORAGE_DIR", "ADMIN_S3_ENDPOINT", "ADMIN_S3_REGION", "ADMIN_S3_BUCKET", "ADMIN_CLIENT_CA", "ADMIN_TLS_CERT",
	"ADMIN_MASTER_KEY_DRIVER", "ADMIN_MASTER_KEY_URL", "ADMIN_MASTER_KEY_NAME",
	"OTEL_LOGS_EXPORTER", "OTEL_TRACES_EXPORTER", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL",
}

type Instance struct {
	Process string `json:"process"`
	// shortcut: two instances sharing a hostname share one row, give each its own hostname until a generated instance ID is needed
	Instance  string            `json:"instance"`
	Version   string            `json:"version"`
	StartedAt time.Time         `json:"started_at"`
	SeenAt    time.Time         `json:"seen_at"`
	Config    map[string]string `json:"config"`
	MasterKey *Check            `json:"-"`
	Locations *Check            `json:"-"`
}

type Recorder interface {
	Record(ctx context.Context, me Instance) error
	Forget(ctx context.Context, me Instance) error
}

// shortcut: lists only the variables set, not the defaults a process falls back to, read the parsed config once an operator needs them
func Config(prefix string, environ []string) map[string]string {
	config := map[string]string{}
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, prefix) && !strings.HasPrefix(name, "OTEL_") {
			continue
		}
		if !slices.Contains(shown, name) {
			value = masked
		}
		config[name] = value
	}
	return config
}

func Heartbeat(ctx context.Context, logs log.LoggerProvider, recorder Recorder, me Instance, masterKey model.Keys, locations LocationCheck) (stop func()) {
	logger := logs.Logger(scope)
	checkToken := tokenCheck(logger, me.Process, masterKey)
	write := func(ctx context.Context) error {
		if err := recorder.Record(ctx, me); err != nil && ctx.Err() == nil {
			return err
		}
		return nil
	}
	record := func(ctx context.Context) error {
		me.MasterKey = checkToken(ctx)
		if err := write(ctx); err != nil || locations == nil {
			return err
		}
		me.Locations = locationsVerdict(ctx, logger, locations)
		return write(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := record(ctx); err != nil {
			telemetry.Warn(ctx, logger, "record the instance", telemetry.ErrorAttr(err))
		}
		job.Every(ctx, logs, job.SweepInterval, "record the instance", record)
		forgetCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
		defer cancel()
		if err := recorder.Forget(forgetCtx, me); err != nil {
			telemetry.Warn(forgetCtx, logger, "forget the instance", telemetry.ErrorAttr(err))
		}
	})
	return func() { cancel(); wg.Wait() }
}
