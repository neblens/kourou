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

	"github.com/neblens/kourou/domain/job"
	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/domain/organisation"
	"github.com/neblens/kourou/domain/serviceaccount"
)

const (
	shutdownTimeout       = 10 * time.Second
	readHeaderTimeout     = 10 * time.Second
	sweepInterval         = 10 * time.Minute
	jobInterval           = 5 * time.Second
	jobLease              = time.Minute
	minAdminKeyLength     = 32
	defaultMaxArchiveSize = 2 << 30
)

type Config struct {
	Addr            string
	AdminKey        string
	MaxArchiveSize  string
	Organisations   organisation.Repository
	ServiceAccounts serviceaccount.Repository
	Models          model.Repository
	Storage         model.Storage
	Jobs            job.Queue
}

type Server struct {
	cfg     Config
	handler http.Handler
}

func New(cfg Config) (*Server, error) {
	maxArchiveSize, err := preflight(cfg)
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, handler: newHandler(cfg, maxArchiveSize)}, nil
}

func preflight(cfg Config) (int64, error) {
	if cfg.AdminKey == "" {
		return 0, errors.New("ADMIN_KEY is not set")
	}
	if len(cfg.AdminKey) < minAdminKeyLength {
		return 0, fmt.Errorf("ADMIN_KEY must be at least %d characters", minAdminKeyLength)
	}
	if cfg.MaxArchiveSize == "" {
		return defaultMaxArchiveSize, nil
	}
	size, err := strconv.ParseInt(cfg.MaxArchiveSize, 10, 64)
	if err != nil {
		return 0, errors.New("MAX_ARCHIVE_SIZE must be a number of bytes")
	}
	if err := organisation.ValidCap(size); err != nil {
		return 0, fmt.Errorf("MAX_ARCHIVE_SIZE: %w", err)
	}
	return size, nil
}

func (s *Server) Run(ctx context.Context) error {
	sweepCtx, stopSweep := context.WithCancel(ctx)
	var sweeper sync.WaitGroup
	defer sweeper.Wait()
	defer stopSweep()
	sweeper.Go(func() {
		job.Every(sweepCtx, sweepInterval, "sweep unfinished uploads", func(ctx context.Context) error {
			return s.cfg.Models.CancelExpired(ctx, time.Now())
		})
	})
	handlers := jobHandlers(s.cfg.Storage)
	sweeper.Go(func() { job.Run(sweepCtx, s.cfg.Jobs, jobInterval, jobLease, handlers) })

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

func jobHandlers(storage model.Storage) map[string]job.Handler {
	return map[string]job.Handler{model.KindPurgeFiles: model.PurgeFiles(storage)}
}
