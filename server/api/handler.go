package api

import (
	"net/http"
	"time"

	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/server/common/web"
)

type routes struct {
	Config
	maxFileSize   int64
	uploads       chan struct{}
	uploadLinks   links
	downloadLinks links
	idleTimeout   time.Duration
	limits        limits
	logger        log.Logger
	downloads     *downloadTally
}

func newHandler(cfg Config, maxFileSize int64, idleTimeout time.Duration, limits limits, downloads *downloadTally) http.Handler {
	mux := http.NewServeMux()
	rt := routes{cfg, maxFileSize, make(chan struct{}, maxConcurrentUploads), newLinks(cfg.LinkKey, uploadPurpose), newLinks(cfg.LinkKey, downloadPurpose), idleTimeout, limits, cfg.Logs.Logger(scope), downloads}
	mux.Handle("POST /models", rt.authed(rt.limits.write, rt.createModel))
	mux.Handle("GET /models", rt.authed(rt.limits.read, rt.listModels))
	mux.Handle("GET /models/{model_id}", rt.authed(rt.limits.read, rt.getModel))
	mux.Handle("DELETE /models/{model_id}", rt.authed(rt.limits.write, rt.deleteModel))
	mux.Handle("POST /models/{model_id}/versions", rt.authed(rt.limits.write, rt.createVersion))
	mux.Handle("GET /models/{model_id}/versions", rt.authed(rt.limits.read, rt.listVersions))
	mux.Handle("GET /models/{model_id}/versions/{version_id}", rt.authed(rt.limits.read, rt.getVersion))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}", rt.authed(rt.limits.write, rt.deleteVersion))
	mux.Handle("POST /models/{model_id}/versions/{version_id}/builds", rt.authed(rt.limits.transfer, rt.startBuildUpload))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds/{build_id}/upload", rt.authed(rt.limits.read, rt.uploadStatus))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}/upload", rt.authed(rt.limits.write, rt.cancelUpload))
	mux.Handle("PUT /models/{model_id}/versions/{version_id}/builds/{build_id}/file", requireSignedLink(rt.uploadLinks, rt.receiveChunk))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds/{build_id}/file", rt.serveFile())
	mux.Handle("POST /models/{model_id}/versions/{version_id}/builds/{build_id}/links", rt.authed(rt.limits.link, rt.createDownloadLink))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}", rt.authed(rt.limits.write, rt.deleteBuild))
	mux.Handle("PUT /models/{model_id}/tags/{key}", rt.authed(rt.limits.write, rt.setTag))
	mux.Handle("DELETE /models/{model_id}/tags/{key}", rt.authed(rt.limits.write, rt.removeTag))
	mux.Handle("GET /storage", rt.authed(rt.limits.read, rt.storage))
	mux.Handle("GET /tags/{key}/storage", rt.authed(rt.limits.read, rt.keyStorage))
	mux.Handle("GET /tags/{key}/{value}/storage", rt.authed(rt.limits.read, rt.tagStorage))
	mux.Handle("PUT /tags/{key}/{value}/storage-limit", rt.authed(rt.limits.write, rt.setTagLimit))
	mux.Handle("POST /subscriptions", rt.authed(rt.limits.write, rt.createSubscription))
	mux.Handle("GET /subscriptions", rt.authed(rt.limits.read, rt.listSubscriptions))
	mux.Handle("DELETE /subscriptions/{subscription_id}", rt.authed(rt.limits.write, rt.deleteSubscription))
	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	root.Handle("/", limits.byIP(mux))
	return web.Observe(web.Telemetry{Logs: cfg.Logs, Traces: cfg.Traces, TrustedProxies: limits.trustedProxies, PublicEndpoint: true}, root)
}
