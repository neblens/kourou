package admin

import (
	"context"
	"net/http"
	"sync"

	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type Config struct {
	Addr            string
	CertFile        string
	KeyFile         string
	ClientCAFile    string
	Organisations   organisation.Repository
	ServiceAccounts serviceaccount.Repository
	RateLimits      RateLimits
}

type RateLimits struct {
	Read, Write string
}

type Server struct {
	server *http.Server
	limits limits
}

func New(cfg Config) (*Server, error) {
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return nil, err
	}
	limits, err := newLimits(cfg.RateLimits)
	if err != nil {
		return nil, err
	}
	return &Server{&http.Server{
		Addr:      cfg.Addr,
		Handler:   newHandler(cfg, limits),
		TLSConfig: tlsCfg,
	}, limits}, nil
}

func (s *Server) Run(ctx context.Context) error {
	sweepCtx, stopSweep := context.WithCancel(ctx)
	var sweeper sync.WaitGroup
	defer sweeper.Wait()
	defer stopSweep()
	sweeper.Go(func() { web.SweepLimiters(sweepCtx, s.limits.certificates) })
	return web.Serve(ctx, "admin", s.server, func() error { return s.server.ListenAndServeTLS("", "") })
}
