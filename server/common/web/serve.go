package web

import (
	"context"
	"errors"
	stdlog "log"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/telemetry"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = time.Minute
	readTimeout       = time.Minute
)

type serverErrors struct {
	logger log.Logger
}

func (s serverErrors) Write(p []byte) (int, error) {
	message := strings.TrimSpace(string(p))
	if strings.HasPrefix(message, "http: panic serving") {
		telemetry.Error(context.Background(), s.logger, message)
		return len(p), nil
	}
	if isTCPProbe(message) {
		return len(p), nil
	}
	telemetry.Warn(context.Background(), s.logger, message)
	return len(p), nil
}

func isTCPProbe(message string) bool {
	return strings.HasPrefix(message, "http: TLS handshake error") && (strings.HasSuffix(message, ": EOF") || strings.HasSuffix(message, ": connection reset by peer"))
}

func Serve(ctx context.Context, logger log.Logger, name string, server *http.Server, listen func() error) error {
	return serve(ctx, logger, name, server, listen, readTimeout)
}

func serve(ctx context.Context, logger log.Logger, name string, server *http.Server, listen func() error, readTimeout time.Duration) error {
	server.ReadHeaderTimeout = readHeaderTimeout
	server.ReadTimeout = readTimeout
	server.IdleTimeout = idleTimeout
	server.ErrorLog = stdlog.New(serverErrors{logger}, "", 0)
	errs := make(chan error, 1)
	go func() {
		telemetry.Info(ctx, logger, name+" listening", attribute.String("addr", server.Addr))
		errs <- listen()
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return errors.Join(err, server.Close())
	}
	if err := <-errs; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
