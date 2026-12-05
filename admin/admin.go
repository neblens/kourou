package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/neblens/kourou/domain/organisation"
	"github.com/neblens/kourou/domain/serviceaccount"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
)

type Config struct {
	Addr            string
	CertFile        string
	KeyFile         string
	ClientCAFile    string
	MaxArchiveSize  string
	Organisations   organisation.Repository
	ServiceAccounts serviceaccount.Repository
}

type Server struct {
	server *http.Server
}

func New(cfg Config) (*Server, error) {
	maxArchiveSize, err := organisation.ParseDefaultCap(cfg.MaxArchiveSize)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Server{&http.Server{
		Addr:              cfg.Addr,
		Handler:           newHandler(cfg, maxArchiveSize),
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: readHeaderTimeout,
	}}, nil
}

func (s *Server) Run(ctx context.Context) error {
	errs := make(chan error, 1)
	go func() {
		slog.Info("admin listening", "addr", s.server.Addr)
		errs <- s.server.ListenAndServeTLS("", "")
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := s.server.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errs; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
