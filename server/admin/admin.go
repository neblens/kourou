package admin

import (
	"context"
	"fmt"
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
	MaxArchiveSize  string
	Organisations   organisation.Repository
	ServiceAccounts serviceaccount.Repository
}

type Server struct {
	server *http.Server
}

func New(cfg Config) (*Server, error) {
	maxArchiveSize, err := organisation.ParseDefaultCap(cfg.MaxArchiveSize)
	if err != nil {
		return nil, fmt.Errorf("MAX_ARCHIVE_SIZE: %w", err)
	}
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Server{&http.Server{
		Addr:      cfg.Addr,
		Handler:   newHandler(cfg, maxArchiveSize),
		TLSConfig: tlsCfg,
	}}, nil
}

func (s *Server) Run(ctx context.Context) error {
	return web.Serve(ctx, "admin", s.server, func() error { return s.server.ListenAndServeTLS("", "") })
}
