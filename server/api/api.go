package api

import (
	"cmp"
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
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/core/telemetry"
	"github.com/neblens/kourou/server/common/web"
)

const (
	scope            = "github.com/neblens/kourou/server/api"
	sweepInterval    = 10 * time.Minute
	flushInterval    = 5 * time.Second
	flushTimeout     = 10 * time.Second
	jobInterval      = 5 * time.Second
	jobLease         = time.Minute
	minLinkKeyLength = 32
	notifyLoops      = 8
)

type Config struct {
	Addr                string
	LinkKey             string
	MaxFileSize         string
	TrustedProxies      string
	RateLimits          RateLimits
	ServiceAccounts     serviceaccount.Authenticator
	Models              model.Repository
	Storage             model.Storage
	Jobs                job.Queue
	Subscriptions       subscription.Repository
	WebhookAllowedCIDRs string
	Logs                log.LoggerProvider
	Traces              trace.TracerProvider
}

type RateLimits struct {
	IP, Read, Write, Transfer, Link string
}

type Server struct {
	cfg       Config
	handler   http.Handler
	webhooks  *http.Client
	downloads *downloadTally
}

func New(cfg Config) (*Server, error) {
	maxFileSize, err := preflight(cfg)
	if err != nil {
		return nil, err
	}
	allowed, err := web.ParsePrefixes(cfg.WebhookAllowedCIDRs)
	if err != nil {
		return nil, fmt.Errorf("API_WEBHOOK_ALLOWED_CIDRS: %w", err)
	}
	limits, err := newLimits(cfg)
	if err != nil {
		return nil, err
	}
	downloads := newDownloadTally(time.Now)
	return &Server{cfg: cfg, handler: newHandler(cfg, maxFileSize, idleTimeout, limits, downloads), webhooks: webhookClient(allowed), downloads: downloads}, nil
}

func preflight(cfg Config) (int64, error) {
	if cfg.LinkKey == "" {
		return 0, errors.New("API_LINK_KEY is not set")
	}
	if len(cfg.LinkKey) < minLinkKeyLength {
		return 0, fmt.Errorf("API_LINK_KEY must be at least %d characters", minLinkKeyLength)
	}
	size, err := organisation.ParseDefaultCap(cfg.MaxFileSize)
	if err != nil {
		return 0, fmt.Errorf("API_MAX_FILE_SIZE: %w", err)
	}
	return size, nil
}

func (s *Server) Run(ctx context.Context) error {
	sweepCtx, stopSweep := context.WithCancel(ctx)
	var sweeper sync.WaitGroup
	defer stopSweep()
	sweeper.Go(func() {
		job.Every(sweepCtx, s.cfg.Logs, sweepInterval, "sweep unfinished uploads", func(ctx context.Context) error {
			return s.cfg.Models.CancelExpired(ctx, time.Now())
		})
	})
	sweeper.Go(func() {
		job.Every(sweepCtx, s.cfg.Logs, flushInterval, "flush download usage", s.flushDownloads)
	})
	handlers := jobHandlers(s.cfg, s.webhooks, time.Now)
	sweeper.Go(func() { runJobs(sweepCtx, s.cfg.Logs, s.cfg.Jobs, jobInterval, handlers) })

	server := &http.Server{Addr: s.cfg.Addr, Handler: s.handler}
	logger := s.cfg.Logs.Logger(scope)
	err := web.Serve(ctx, logger, "api", server, server.ListenAndServe)
	stopSweep()
	sweeper.Wait()
	if flushErr := s.flushDownloads(ctx); flushErr != nil {
		telemetry.Error(ctx, logger, "flush download usage", telemetry.ErrorAttr(flushErr))
	}
	return err
}

func (s *Server) flushDownloads(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
	defer cancel()
	return s.downloads.flush(ctx, s.cfg.Models)
}

func runJobs(ctx context.Context, logs log.LoggerProvider, queue job.Queue, interval time.Duration, handlers map[string]job.Handler) {
	var loops sync.WaitGroup
	defer loops.Wait()
	loopsPerKind := map[string]int{subscription.KindNotifyUpload: notifyLoops}
	for kind, handle := range handlers {
		only := map[string]job.Handler{kind: handle}
		for range cmp.Or(loopsPerKind[kind], 1) {
			loops.Go(func() { job.Run(ctx, logs, queue, interval, jobLease, only) })
		}
	}
}

func jobHandlers(cfg Config, webhooks *http.Client, now func() time.Time) map[string]job.Handler {
	return map[string]job.Handler{
		model.KindPurgeFiles:          model.PurgeFiles(cfg.Storage),
		subscription.KindNotifyUpload: subscription.Deliver(cfg.Subscriptions, webhooks, now),
	}
}
