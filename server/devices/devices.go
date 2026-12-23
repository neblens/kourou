package devices

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/telemetry"
	"github.com/neblens/kourou/server/common/links"
	"github.com/neblens/kourou/server/common/web"
)

const (
	scope         = "github.com/neblens/kourou/server/devices"
	flushInterval = 5 * time.Second
	flushTimeout  = 10 * time.Second
	idleTimeout   = time.Minute
)

type downloads interface {
	model.TaggedBuildReader
	model.DownloadUsageReader
	AddDownloadedBytes(ctx context.Context, downloaded map[model.MonthlyDownload]int64) error
}

type Config struct {
	Addr                  string
	LinkPublicKeyFile     string
	TrustedProxies        string
	RateLimitIP           string
	Downloads             downloads
	ActiveServiceAccounts serviceaccount.ActiveChecker
	Storage               model.Resolver[model.FileReader]
	Keys                  model.Keys
	Logs                  log.LoggerProvider
	Traces                trace.TracerProvider
}

type Server struct {
	cfg     Config
	handler http.Handler
	tally   *downloadTally
}

func New(cfg Config) (*Server, error) {
	if cfg.LinkPublicKeyFile == "" {
		return nil, errors.New("DEVICES_LINK_PUBLIC_KEY is not set")
	}
	verifier, err := links.LoadVerifier(cfg.LinkPublicKeyFile, cfg.ActiveServiceAccounts)
	if err != nil {
		return nil, fmt.Errorf("DEVICES_LINK_PUBLIC_KEY: %w", err)
	}
	limits, err := newLimits(cfg)
	if err != nil {
		return nil, err
	}
	tally := newDownloadTally(time.Now)
	return &Server{cfg: cfg, handler: newHandler(cfg, verifier, idleTimeout, limits, tally), tally: tally}, nil
}

func (s *Server) Run(ctx context.Context) error {
	flushCtx, stopFlush := context.WithCancel(ctx)
	var flusher sync.WaitGroup
	defer stopFlush()
	flusher.Go(func() {
		job.Every(flushCtx, s.cfg.Logs, flushInterval, "flush download usage", s.flush)
	})
	server := &http.Server{Addr: s.cfg.Addr, Handler: s.handler}
	logger := s.cfg.Logs.Logger(scope)
	err := web.Serve(ctx, logger, "devices", server, server.ListenAndServe)
	stopFlush()
	flusher.Wait()
	if flushErr := s.flush(ctx); flushErr != nil {
		telemetry.Error(ctx, logger, "flush download usage", telemetry.ErrorAttr(flushErr))
	}
	return err
}

func (s *Server) flush(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
	defer cancel()
	return s.tally.flush(ctx, s.cfg.Downloads)
}
