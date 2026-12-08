package api

import (
	"net/http"
)

type routes struct {
	Config
	maxArchiveSize int64
	uploads        chan struct{}
	links          uploadLinks
}

func newHandler(cfg Config, maxArchiveSize int64) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	rt := routes{cfg, maxArchiveSize, make(chan struct{}, maxConcurrentUploads), newUploadLinks(cfg.LinkKey)}
	mux.Handle("POST /models", requireServiceAccount(cfg.ServiceAccounts, rt.createModel))
	mux.Handle("GET /models", requireServiceAccount(cfg.ServiceAccounts, rt.listModels))
	mux.Handle("GET /models/{model_id}", requireServiceAccount(cfg.ServiceAccounts, rt.getModel))
	mux.Handle("DELETE /models/{model_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteModel))
	mux.Handle("POST /models/{model_id}/versions", requireServiceAccount(cfg.ServiceAccounts, rt.startUpload))
	mux.Handle("GET /models/{model_id}/versions", requireServiceAccount(cfg.ServiceAccounts, rt.listVersions))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.uploadStatus))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.cancelUpload))
	mux.Handle("PUT /models/{model_id}/versions/{version_id}/archive", requireSignedLink(rt.links, rt.receiveChunk))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/archive", requireServiceAccount(cfg.ServiceAccounts, rt.fetchFile))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteFile))
	mux.Handle("POST /models/{model_id}/versions/{version_id}/builds", requireServiceAccount(cfg.ServiceAccounts, rt.startBuildUpload))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds", requireServiceAccount(cfg.ServiceAccounts, rt.listBuilds))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds/{build_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.uploadStatus))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.cancelUpload))
	mux.Handle("PUT /models/{model_id}/versions/{version_id}/builds/{build_id}/file", requireSignedLink(rt.links, rt.receiveChunk))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds/{build_id}/file", requireServiceAccount(cfg.ServiceAccounts, rt.fetchFile))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteFile))
	mux.Handle("PUT /models/{model_id}/tags/{key}", requireServiceAccount(cfg.ServiceAccounts, rt.setTag))
	mux.Handle("DELETE /models/{model_id}/tags/{key}", requireServiceAccount(cfg.ServiceAccounts, rt.removeTag))
	mux.Handle("GET /tags/{key}/storage", requireServiceAccount(cfg.ServiceAccounts, rt.keyStorage))
	mux.Handle("GET /tags/{key}/{value}/storage", requireServiceAccount(cfg.ServiceAccounts, rt.tagStorage))
	return mux
}
