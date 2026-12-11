package admin

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"

	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

const scope = "github.com/neblens/kourou/server/admin"

type Config struct {
	Addr            string
	CertFile        string
	KeyFile         string
	ClientCAFile    string
	Organizations   organization.Repository
	ServiceAccounts serviceaccount.Repository
	Operators       operator.Repository
	RateLimits      RateLimits
	Logs            log.LoggerProvider
	Traces          trace.TracerProvider
}

type RateLimits struct {
	Read, Write string
}

type Server struct {
	server *http.Server
	logger log.Logger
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
		Handler:   newHandler(cfg, limits, tlsCfg.ClientCAs),
		TLSConfig: tlsCfg,
	}, cfg.Logs.Logger(scope)}, nil
}

func (s *Server) Run(ctx context.Context) error {
	return web.Serve(ctx, s.logger, "admin", s.server, func() error { return s.server.ListenAndServeTLS("", "") })
}
