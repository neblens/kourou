package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/domain/organisation"
	"github.com/neblens/kourou/domain/serviceaccount"
)

const (
	shutdownTimeout       = 10 * time.Second
	readHeaderTimeout     = 10 * time.Second
	sweepInterval         = 10 * time.Minute
	minAdminKeyLength     = 32
	defaultMaxConfigSize  = 1 << 20
	defaultMaxWeightsSize = 2 << 30
)

type Config struct {
	Addr            string
	AdminKey        string
	MaxConfigSize   string
	MaxWeightsSize  string
	Organisations   organisation.Repository
	ServiceAccounts serviceaccount.Repository
	Models          model.Repository
	Storage         model.Storage
}

type Server struct {
	cfg     Config
	handler http.Handler
}

func New(cfg Config) (*Server, error) {
	caps, err := preflight(cfg)
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, handler: newHandler(cfg, caps)}, nil
}

func preflight(cfg Config) (model.Caps, error) {
	if cfg.AdminKey == "" {
		return model.Caps{}, errors.New("ADMIN_KEY is not set")
	}
	if len(cfg.AdminKey) < minAdminKeyLength {
		return model.Caps{}, fmt.Errorf("ADMIN_KEY must be at least %d characters", minAdminKeyLength)
	}
	config, err := parseCap("MAX_CONFIG_SIZE", cfg.MaxConfigSize, defaultMaxConfigSize)
	if err != nil {
		return model.Caps{}, err
	}
	weights, err := parseCap("MAX_WEIGHTS_SIZE", cfg.MaxWeightsSize, defaultMaxWeightsSize)
	if err != nil {
		return model.Caps{}, err
	}
	return model.Caps{Config: config, Weights: weights}, nil
}

func parseCap(name, value string, fallback int64) (int64, error) {
	if value == "" {
		return fallback, nil
	}
	size, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be a number of bytes", name)
	}
	if err := organisation.ValidCap(size); err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return size, nil
}

func (s *Server) Run(ctx context.Context) error {
	sweepCtx, stopSweep := context.WithCancel(ctx)
	var sweeper sync.WaitGroup
	defer sweeper.Wait()
	defer stopSweep()
	sweeper.Go(func() { s.sweep(sweepCtx) })

	server := &http.Server{Addr: s.cfg.Addr, Handler: s.handler, ReadHeaderTimeout: readHeaderTimeout}
	errs := make(chan error, 1)
	go func() {
		slog.Info("api listening", "addr", s.cfg.Addr)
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

func (s *Server) sweep(ctx context.Context) {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := model.Sweep(ctx, s.cfg.Models, s.cfg.Storage, time.Now()); err != nil {
				slog.Error("sweep unfinished uploads", "error", err)
			}
		}
	}
}
