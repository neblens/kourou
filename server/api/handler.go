package api

import (
	"net/http"
	"time"
)

type routes struct {
	Config
	maxFileSize   int64
	uploads       chan struct{}
	uploadLinks   links
	downloadLinks links
	idleTimeout   time.Duration
}

func newHandler(cfg Config, maxFileSize int64, idleTimeout time.Duration) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	rt := routes{cfg, maxFileSize, make(chan struct{}, maxConcurrentUploads), newLinks(cfg.LinkKey, uploadPurpose), newLinks(cfg.LinkKey, downloadPurpose), idleTimeout}
	mux.Handle("POST /models", requireServiceAccount(cfg.ServiceAccounts, rt.createModel))
	mux.Handle("GET /models", requireServiceAccount(cfg.ServiceAccounts, rt.listModels))
	mux.Handle("GET /models/{model_id}", requireServiceAccount(cfg.ServiceAccounts, rt.getModel))
	mux.Handle("DELETE /models/{model_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteModel))
	mux.Handle("POST /models/{model_id}/versions", requireServiceAccount(cfg.ServiceAccounts, rt.createVersion))
	mux.Handle("GET /models/{model_id}/versions", requireServiceAccount(cfg.ServiceAccounts, rt.listVersions))
	mux.Handle("GET /models/{model_id}/versions/{version_id}", requireServiceAccount(cfg.ServiceAccounts, rt.getVersion))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteVersion))
	mux.Handle("POST /models/{model_id}/versions/{version_id}/builds", requireServiceAccount(cfg.ServiceAccounts, rt.startBuildUpload))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds/{build_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.uploadStatus))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.cancelUpload))
	mux.Handle("PUT /models/{model_id}/versions/{version_id}/builds/{build_id}/file", requireSignedLink(rt.uploadLinks, rt.receiveChunk))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds/{build_id}/file", rt.serveFile())
	mux.Handle("POST /models/{model_id}/versions/{version_id}/builds/{build_id}/links", requireServiceAccount(cfg.ServiceAccounts, rt.createDownloadLink))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteBuild))
	mux.Handle("PUT /models/{model_id}/tags/{key}", requireServiceAccount(cfg.ServiceAccounts, rt.setTag))
	mux.Handle("DELETE /models/{model_id}/tags/{key}", requireServiceAccount(cfg.ServiceAccounts, rt.removeTag))
	mux.Handle("GET /storage", requireServiceAccount(cfg.ServiceAccounts, rt.storage))
	mux.Handle("GET /tags/{key}/storage", requireServiceAccount(cfg.ServiceAccounts, rt.keyStorage))
	mux.Handle("GET /tags/{key}/{value}/storage", requireServiceAccount(cfg.ServiceAccounts, rt.tagStorage))
	mux.Handle("PUT /tags/{key}/{value}/storage-limit", requireServiceAccount(cfg.ServiceAccounts, rt.setTagLimit))
	return mux
}
