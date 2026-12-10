package devices

import (
	"net/http"
	"time"

	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/links"
	"github.com/neblens/kourou/server/common/web"
)

type routes struct {
	Config
	verifier    links.Verifier
	idleTimeout time.Duration
	logger      log.Logger
	tally       *downloadTally
}

func newHandler(cfg Config, verifier links.Verifier, idleTimeout time.Duration, limits limits, tally *downloadTally) http.Handler {
	rt := routes{cfg, verifier, idleTimeout, cfg.Logs.Logger(scope), tally}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/file", func(w http.ResponseWriter, r *http.Request) {
		if err := rt.serveFile(w, r); err != nil {
			web.Fail(w, r, err)
		}
	})
	mux.HandleFunc("/", web.NotFound)
	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	root.Handle("/", limits.byIP(mux))
	return web.Observe(web.Telemetry{Logs: cfg.Logs, Traces: cfg.Traces, TrustedProxies: limits.trustedProxies, PublicEndpoint: true}, root)
}

func fileRef(r *http.Request) model.FileRef {
	return model.FileRef{ModelID: r.PathValue("model_id"), VersionID: r.PathValue("version_id"), BuildID: r.PathValue("build_id")}
}
