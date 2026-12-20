package api

import (
	"net/http"
	"time"

	"github.com/neblens/kourou/server/common/links"
	"github.com/neblens/kourou/server/common/web"
)

type routes struct {
	Config
	maxFileSize   int64
	signer        links.Signer
	verifier      links.Verifier
	idleTimeout   time.Duration
	chunkDeadline func(now time.Time, length int64) time.Time
	limits        limits
	plainHTTP     bool
}

func newHandler(cfg Config, maxFileSize int64, signer links.Signer, verifier links.Verifier, idleTimeout time.Duration, chunkDeadline func(time.Time, int64) time.Time, limits limits, origins []string, plainHTTP bool) http.Handler {
	mux := http.NewServeMux()
	rt := routes{cfg, maxFileSize, signer, verifier, idleTimeout, chunkDeadline, limits, plainHTTP}
	mux.Handle("POST /v1/models", rt.authed(rt.limits.write, rt.createModel))
	mux.Handle("GET /v1/models", rt.authed(rt.limits.read, rt.listModels))
	mux.Handle("GET /v1/models/{model_id}", rt.authed(rt.limits.read, rt.getModel))
	mux.Handle("DELETE /v1/models/{model_id}", rt.authed(rt.limits.write, rt.deleteModel))
	mux.Handle("PUT /v1/models/{model_id}/builds/{runtime}/{quantization}", rt.authed(rt.limits.write, rt.addDeclaredBuild))
	mux.Handle("DELETE /v1/models/{model_id}/builds/{runtime}/{quantization}", rt.authed(rt.limits.write, rt.deleteDeclaredBuild))
	mux.Handle("POST /v1/models/{model_id}/versions", rt.authed(rt.limits.write, rt.createVersion))
	mux.Handle("GET /v1/models/{model_id}/versions", rt.authed(rt.limits.read, rt.listVersions))
	mux.Handle("GET /v1/models/{model_id}/versions/{version_id}", rt.authed(rt.limits.read, rt.getVersion))
	mux.Handle("PATCH /v1/models/{model_id}/versions/{version_id}", rt.authed(rt.limits.write, rt.updateVersion))
	mux.Handle("DELETE /v1/models/{model_id}/versions/{version_id}", rt.authed(rt.limits.write, rt.deleteVersion))
	mux.Handle("POST /v1/models/{model_id}/versions/{version_id}/builds", rt.authed(rt.limits.transfer, rt.startBuildUpload))
	mux.Handle("GET /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/upload", rt.authed(rt.limits.read, rt.uploadStatus))
	mux.Handle("DELETE /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/upload", rt.authed(rt.limits.write, rt.cancelUpload))
	mux.Handle("PUT /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/file", allowUploadOrigins(origins, rt.requireUploadLink(rt.receiveChunk)))
	mux.Handle("OPTIONS /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/file", preflightUpload(origins))
	mux.Handle("POST /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/links", rt.authed(rt.limits.link, rt.createDownloadLink))
	mux.Handle("DELETE /v1/models/{model_id}/versions/{version_id}/builds/{build_id}", rt.authed(rt.limits.write, rt.deleteBuild))
	mux.Handle("PUT /v1/models/{model_id}/tags/{key}", rt.authed(rt.limits.write, rt.setTag))
	mux.Handle("DELETE /v1/models/{model_id}/tags/{key}", rt.authed(rt.limits.write, rt.removeTag))
	mux.Handle("GET /v1/formats", rt.authed(rt.limits.read, rt.formats))
	mux.Handle("GET /v1/storage", rt.authed(rt.limits.read, rt.storage))
	mux.Handle("GET /v1/tags/{key}", rt.authed(rt.limits.read, rt.keyStorage))
	mux.Handle("GET /v1/tags/{key}/{value}", rt.authed(rt.limits.read, rt.tagStorage))
	mux.Handle("PATCH /v1/tags/{key}/{value}", rt.authed(rt.limits.write, rt.setTagLimits))
	mux.Handle("POST /v1/subscriptions", rt.authed(rt.limits.write, rt.createSubscription))
	mux.Handle("GET /v1/subscriptions", rt.authed(rt.limits.read, rt.listSubscriptions))
	mux.Handle("DELETE /v1/subscriptions/{subscription_id}", rt.authed(rt.limits.write, rt.deleteSubscription))
	mux.Handle("POST /v1/subscriptions/{subscription_id}/replay", rt.authed(rt.limits.write, rt.replaySubscription))
	mux.Handle("GET /v1/notifications", rt.authed(rt.limits.read, rt.getNotificationSettings))
	mux.Handle("PATCH /v1/notifications", rt.authed(rt.limits.write, rt.setNotificationSettings))
	mux.HandleFunc("/", web.NotFound)
	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	root.Handle("/", limits.byIP(mux))
	return web.Observe(web.Telemetry{Logs: cfg.Logs, Traces: cfg.Traces, TrustedProxies: limits.trustedProxies, PublicEndpoint: true}, root)
}
