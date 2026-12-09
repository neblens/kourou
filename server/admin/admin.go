package admin

import (
	"context"
	"net/http"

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
	}}, nil
}

func (s *Server) Run(ctx context.Context) error {
	return web.Serve(ctx, "admin", s.server, func() error { return s.server.ListenAndServeTLS("", "") })
}
