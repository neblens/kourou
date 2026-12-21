package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/server/common/web"
)

const (
	scope       = "github.com/neblens/kourou/server/api"
	jobInterval = 5 * time.Second
	jobLease    = time.Minute
	notifyLoops = 8
)

type Config struct {
	Addr                  string
	LinkSigningKeyFile    string
	DevicesURL            string
	MaxFileSize           string
	TrustedProxies        string
	UploadOrigins         string
	RateLimits            RateLimits
	ServiceAccounts       serviceaccount.Authenticator
	ActiveServiceAccounts serviceaccount.ActiveChecker
	Models                model.Repository
	Storage               model.Storage
	Keys                  model.Keys
	Jobs                  job.Queue
	Subscriptions         subscription.Repository
	WebhookAllowedCIDRs   string
	WebhookHTTPCIDRs      string
	Logs                  log.LoggerProvider
	Traces                trace.TracerProvider
}

type RateLimits struct {
	IP, Read, Write, Transfer, Link, Chunk string
}

type Server struct {
	cfg      Config
	handler  http.Handler
	webhooks *http.Client
}

func New(cfg Config) (*Server, error) {
	maxFileSize, err := preflight(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.DevicesURL, err = parseDevicesURL(cfg.DevicesURL); err != nil {
		return nil, err
	}
	signer, err := loadSigner(cfg.LinkSigningKeyFile)
	if err != nil {
		return nil, err
	}
	allowed, err := web.ParsePrefixes(cfg.WebhookAllowedCIDRs)
	if err != nil {
		return nil, fmt.Errorf("API_WEBHOOK_ALLOWED_CIDRS: %w", err)
	}
	plain, err := web.ParsePrefixes(cfg.WebhookHTTPCIDRs)
	if err != nil {
		return nil, fmt.Errorf("API_WEBHOOK_HTTP_CIDRS: %w", err)
	}
	if err := checkPrivateRanges(plain); err != nil {
		return nil, fmt.Errorf("API_WEBHOOK_HTTP_CIDRS: %w", err)
	}
	origins, err := parseUploadOrigins(cfg.UploadOrigins)
	if err != nil {
		return nil, err
	}
	limits, err := newLimits(cfg)
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, handler: newHandler(cfg, maxFileSize, signer, signer.Verifier(cfg.ActiveServiceAccounts), idleTimeout, model.ChunkDeadline, limits, origins, len(plain) > 0), webhooks: webhookClient(allowed, plain)}, nil
}

func preflight(cfg Config) (int64, error) {
	size, err := organization.ParseDefaultCap(cfg.MaxFileSize)
	if err != nil {
		return 0, fmt.Errorf("API_DEFAULT_MAX_FILE_SIZE: %w", err)
	}
	return size, nil
}

func (s *Server) Run(ctx context.Context) error {
	if err := subscription.EncryptSecrets(ctx, s.cfg.Subscriptions, s.cfg.Keys); err != nil {
		return fmt.Errorf("master key: encrypt subscription secrets: %w", err)
	}
	sweepCtx, stopSweep := context.WithCancel(ctx)
	var sweeper sync.WaitGroup
	defer stopSweep()
	sweeper.Go(func() {
		job.Every(sweepCtx, s.cfg.Logs, job.SweepInterval, "sweep unfinished uploads", func(ctx context.Context) error {
			return s.cfg.Models.CancelExpired(ctx, time.Now())
		})
	})
	sweeper.Go(func() {
		job.Every(sweepCtx, s.cfg.Logs, job.SweepInterval, "purge notifications kept over 30 days", func(ctx context.Context) error {
			return s.cfg.Subscriptions.Purge(ctx, time.Now().Add(-subscription.KeptFor))
		})
	})
	handlers := jobHandlers(s.cfg, s.webhooks, time.Now)
	sweeper.Go(func() { runJobs(sweepCtx, s.cfg.Logs, s.cfg.Jobs, jobInterval, handlers) })

	server := &http.Server{Addr: s.cfg.Addr, Handler: s.handler}
	logger := s.cfg.Logs.Logger(scope)
	err := web.Serve(ctx, logger, "api", server, server.ListenAndServe)
	stopSweep()
	sweeper.Wait()
	return err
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
		subscription.KindNotifyUpload: subscription.Deliver(cfg.Subscriptions, cfg.Keys, webhooks, now),
	}
}
