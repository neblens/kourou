package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

const (
	sweepInterval    = 10 * time.Minute
	jobInterval      = 5 * time.Second
	jobLease         = time.Minute
	minLinkKeyLength = 32
)

type Config struct {
	Addr            string
	LinkKey         string
	MaxFileSize     string
	TrustedProxies  string
	RateLimits      RateLimits
	ServiceAccounts serviceaccount.Authenticator
	Models          model.Repository
	Storage         model.Storage
	Jobs            job.Queue
}

type RateLimits struct {
	IP, Read, Write, Transfer, Link string
}

type Server struct {
	cfg     Config
	handler http.Handler
	limits  limits
}

func New(cfg Config) (*Server, error) {
	maxFileSize, err := preflight(cfg)
	if err != nil {
		return nil, err
	}
	limits, err := newLimits(cfg)
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, handler: newHandler(cfg, maxFileSize, idleTimeout, limits), limits: limits}, nil
}

func preflight(cfg Config) (int64, error) {
	if cfg.LinkKey == "" {
		return 0, errors.New("LINK_KEY is not set")
	}
	if len(cfg.LinkKey) < minLinkKeyLength {
		return 0, fmt.Errorf("LINK_KEY must be at least %d characters", minLinkKeyLength)
	}
	size, err := organisation.ParseDefaultCap(cfg.MaxFileSize)
	if err != nil {
		return 0, fmt.Errorf("MAX_FILE_SIZE: %w", err)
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
	sweeper.Go(func() { web.SweepLimiters(sweepCtx, s.limits.ips, s.limits.endpoints) })

	server := &http.Server{Addr: s.cfg.Addr, Handler: s.handler}
	return web.Serve(ctx, "api", server, server.ListenAndServe)
}

func jobHandlers(storage model.Storage) map[string]job.Handler {
	return map[string]job.Handler{model.KindPurgeFiles: model.PurgeFiles(storage)}
}
