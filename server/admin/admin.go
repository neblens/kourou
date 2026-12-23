package admin

import (
	"context"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/pqtls"
	"github.com/neblens/kourou/core/telemetry"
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
	Install         install.Repository
	Locations       location.Repository
	Keys            model.Keys
	Storage         func(context.Context) error
	Version         string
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

const certificateCheckEvery = 24 * time.Hour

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
	s.checkCertificate(ctx)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() {
		ticker := time.NewTicker(certificateCheckEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.checkCertificate(ctx)
			}
		}
	})
	return web.Serve(ctx, s.logger, "admin", s.server, func() error { return s.server.ListenAndServeTLS("", "") })
}

func (s *Server) checkCertificate(ctx context.Context) {
	leaf := s.server.TLSConfig.Certificates[0].Leaf
	warning, err := pqtls.Expiry("ADMIN_TLS_CERT", leaf, time.Now())
	notAfter := attribute.String("not_after", leaf.NotAfter.UTC().Format(time.RFC3339))
	switch {
	case err != nil:
		telemetry.Error(ctx, s.logger, err.Error(), notAfter)
	case warning != "":
		telemetry.Warn(ctx, s.logger, warning, notAfter)
	}
}
