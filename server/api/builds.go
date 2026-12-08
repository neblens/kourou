package api

import (
	"net/http"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type startBuildRequest struct {
	Runtime        string `json:"runtime"`
	Quantization   string `json:"quantization"`
	SHA256         string `json:"sha256"`
	Size           int64  `json:"size"`
	UploadLifetime int64  `json:"upload_lifetime"`
}

func (m routes) startBuildUpload(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	req := startBuildRequest{Quantization: model.DefaultQuantization, UploadLifetime: model.DefaultUploadLifetime}
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	b := model.Build{Runtime: req.Runtime, Quantization: req.Quantization, SHA256: req.SHA256, Size: req.Size}
	started, err := model.StartBuildUpload(r.Context(), m.Models, m.Storage, s.OrganisationID, fileRef(r), b, m.archiveCap(r, s), req.UploadLifetime)
	if err != nil {
		return err
	}
	m.writeStarted(w, started)
	return nil
}

func (m routes) listBuilds(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	builds, err := model.ListBuilds(r.Context(), m.Models, s.OrganisationID, fileRef(r))
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, builds)
	return nil
}
