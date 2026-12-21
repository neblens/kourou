package api

import (
	"errors"
	"net/http"
	"time"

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

func (m routes) startBuildUpload(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	req := startBuildRequest{Quantization: model.DefaultQuantization, UploadLifetime: model.DefaultUploadLifetime}
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	b := model.Build{Runtime: req.Runtime, Quantization: req.Quantization, SHA256: req.SHA256, Size: req.Size}
	started, err := model.StartBuildUpload(r.Context(), m.Logs, m.Models, m.Storage, m.Keys, s.OrganizationID, fileRef(r), b, m.fileCap(s), s.StorageLimit, req.UploadLifetime, r.Header.Get(idempotencyKey))
	if err != nil {
		return err
	}
	m.writeUpload(w, r, s, http.StatusCreated, started)
	return nil
}

type downloadLinkRequest struct {
	Lifetime int64 `json:"lifetime"`
}

func (m routes) createDownloadLink(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	req := downloadLinkRequest{Lifetime: model.DefaultLinkLifetime}
	if err := web.DecodeJSON(w, r, &req); err != nil && !errors.Is(err, web.ErrEmptyBody) {
		return err
	}
	f := fileRef(r)
	if err := model.CheckDownloadLink(r.Context(), m.Models, s.OrganizationID, f, req.Lifetime); err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, m.downloadLink(s, f, time.Duration(req.Lifetime)*time.Second))
	return nil
}

func (m routes) deleteBuild(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.DeleteBuild(r.Context(), m.Models, s.OrganizationID, fileRef(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
