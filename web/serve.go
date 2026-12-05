package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
)

// Serve runs listen until ctx is cancelled, then shuts server down gracefully.
func Serve(ctx context.Context, name string, server *http.Server, listen func() error) error {
	server.ReadHeaderTimeout = readHeaderTimeout
	errs := make(chan error, 1)
	go func() {
		slog.Info(name+" listening", "addr", server.Addr)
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
		return err
	}
	if err := <-errs; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
