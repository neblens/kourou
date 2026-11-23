package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/domain/organisation"
	"github.com/neblens/kourou/domain/serviceaccount"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
	minAdminKeyLength = 32
)

type Config struct {
	Addr            string
	AdminKey        string
	Organisations   organisation.Repository
	ServiceAccounts serviceaccount.Repository
	Models          model.Repository
	Storage         model.Storage
}

type Server struct {
	addr    string
	handler http.Handler
}

func New(cfg Config) (*Server, error) {
	if err := preflight(cfg.AdminKey); err != nil {
		return nil, err
	}
	return &Server{addr: cfg.Addr, handler: newHandler(cfg)}, nil
}

func preflight(adminKey string) error {
	if adminKey == "" {
		return errors.New("ADMIN_KEY is not set")
	}
	if len(adminKey) < minAdminKeyLength {
		return fmt.Errorf("ADMIN_KEY must be at least %d characters", minAdminKeyLength)
	}
	return nil
}

func (s *Server) Run(ctx context.Context) error {
	server := &http.Server{Addr: s.addr, Handler: s.handler, ReadHeaderTimeout: readHeaderTimeout}
	errs := make(chan error, 1)
	go func() {
		slog.Info("api listening", "addr", s.addr)
		errs <- server.ListenAndServe()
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
