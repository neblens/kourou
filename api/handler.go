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

	rt := routes{cfg, maxArchiveSize, make(chan struct{}, maxConcurrentUploads), newUploadLinks(cfg.AdminKey)}
	mux.Handle("POST /admin/organisations", requireAdmin(cfg.AdminKey, rt.createOrganisation))
	mux.Handle("GET /admin/organisations", requireAdmin(cfg.AdminKey, rt.listOrganisations))
	mux.Handle("PATCH /admin/organisations/{org_id}", requireAdmin(cfg.AdminKey, rt.setCap))
	mux.Handle("POST /admin/organisations/{org_id}/service-accounts", requireAdmin(cfg.AdminKey, rt.registerServiceAccount))
	mux.Handle("GET /admin/organisations/{org_id}/service-accounts", requireAdmin(cfg.AdminKey, rt.listServiceAccounts))
	mux.Handle("DELETE /admin/organisations/{org_id}/service-accounts/{service_account_id}", requireAdmin(cfg.AdminKey, rt.withdrawServiceAccount))

	mux.Handle("POST /models", requireServiceAccount(cfg.ServiceAccounts, rt.createModel))
	mux.Handle("GET /models", requireServiceAccount(cfg.ServiceAccounts, rt.listModels))
	mux.Handle("DELETE /models/{model_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteModel))
	mux.Handle("POST /models/{model_id}/versions", requireServiceAccount(cfg.ServiceAccounts, rt.startUpload))
	mux.Handle("GET /models/{model_id}/versions", requireServiceAccount(cfg.ServiceAccounts, rt.listVersions))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.uploadStatus))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}/upload", requireServiceAccount(cfg.ServiceAccounts, rt.cancelUpload))
	mux.Handle("PUT /models/{model_id}/versions/{version_id}/archive", requireSignedLink(rt.links, rt.receiveChunk))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/archive", requireServiceAccount(cfg.ServiceAccounts, rt.fetchArchive))
	mux.Handle("DELETE /models/{model_id}/versions/{version_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteVersion))
	mux.Handle("GET /models/{model_id}/versions/{version_id}/builds", requireServiceAccount(cfg.ServiceAccounts, rt.listBuilds))
	mux.Handle("POST /models/{model_id}/profiles", requireServiceAccount(cfg.ServiceAccounts, rt.createProfile))
	mux.Handle("GET /models/{model_id}/profiles", requireServiceAccount(cfg.ServiceAccounts, rt.listProfiles))
	mux.Handle("DELETE /models/{model_id}/profiles/{profile_id}", requireServiceAccount(cfg.ServiceAccounts, rt.deleteProfile))
	mux.Handle("PUT /models/{model_id}/tags/{key}", requireServiceAccount(cfg.ServiceAccounts, rt.setTag))
	mux.Handle("DELETE /models/{model_id}/tags/{key}", requireServiceAccount(cfg.ServiceAccounts, rt.removeTag))
	mux.Handle("GET /tags/{key}/storage", requireServiceAccount(cfg.ServiceAccounts, rt.keyStorage))
	mux.Handle("GET /tags/{key}/{value}/storage", requireServiceAccount(cfg.ServiceAccounts, rt.tagStorage))
	return mux
}
