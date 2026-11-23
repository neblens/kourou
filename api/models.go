package api

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/domain/serviceaccount"
)

const (
	maxUploadBody        = model.MaxWeightsSize
	maxConcurrentUploads = 8
	uploadIdleTimeout    = time.Minute
	uploadRetryAfter     = "10"
)

var errBusy = errors.New("too many uploads in progress, retry later")

type idleTimeoutBody struct {
	io.ReadCloser
	conn *http.ResponseController
}

func (b idleTimeoutBody) Read(p []byte) (int, error) {
	if err := b.conn.SetReadDeadline(time.Now().Add(uploadIdleTimeout)); err != nil {
		return 0, err
	}
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		if clearErr := b.conn.SetReadDeadline(time.Time{}); clearErr != nil {
			return n, clearErr
		}
	}
	return n, err
}

type startUploadRequest struct {
	Name          string `json:"name"`
	ConfigSHA256  string `json:"config_sha256"`
	WeightsSHA256 string `json:"weights_sha256"`
}

func (m routes) createModel(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	name, err := decodeName(w, r)
	if err != nil {
		return err
	}
	created, err := m.Models.CreateModel(r.Context(), s.OrganisationID, name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func (m routes) listModels(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	models, err := m.Models.ListModels(r.Context(), s.OrganisationID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, models)
	return nil
}

func (m routes) listVersions(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	versions, err := model.ListVersions(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, versions)
	return nil
}

func (m routes) startUpload(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	var req startUploadRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := validName(req.Name); err != nil {
		return err
	}
	modelID := r.PathValue("model_id")
	v, err := model.StartUpload(r.Context(), m.Models, s.OrganisationID, modelID, model.Version{Name: req.Name, ConfigSHA256: req.ConfigSHA256, WeightsSHA256: req.WeightsSHA256})
	if err != nil {
		return err
	}
	expires := time.Now().Add(linkLifetime).Truncate(time.Second).UTC()
	writeJSON(w, http.StatusCreated, struct {
		ID         string    `json:"id"`
		ConfigURL  string    `json:"config_url"`
		WeightsURL string    `json:"weights_url"`
		ExpiresAt  time.Time `json:"expires_at"`
	}{v.ID, m.links.url(modelID, v.ID, model.FileConfig, expires), m.links.url(modelID, v.ID, model.FileWeights, expires), expires})
	return nil
}

func (m routes) receiveFile(w http.ResponseWriter, r *http.Request) error {
	select {
	case m.uploads <- struct{}{}:
		defer func() { <-m.uploads }()
	default:
		w.Header().Set("Retry-After", uploadRetryAfter)
		return errBusy
	}
	body := http.MaxBytesReader(w, idleTimeoutBody{r.Body, http.NewResponseController(w)}, maxUploadBody)
	v, stored, err := model.ReceiveFile(r.Context(), m.Models, m.Storage, r.PathValue("model_id"), r.PathValue("version_id"), r.PathValue("file"), body)
	if err != nil {
		return err
	}
	if !stored {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	writeJSON(w, http.StatusCreated, v)
	return nil
}

func (m routes) fetchFile(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	f, err := model.Open(r.Context(), m.Models, m.Storage, s.OrganisationID, r.PathValue("model_id"), r.PathValue("version_id"), r.PathValue("file"))
	if err != nil {
		return err
	}
	defer func() {
		if err := f.Body.Close(); err != nil {
			slog.Error("close file", "path", r.URL.Path, "error", err)
		}
	}()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("Kourou-Sha256", f.SHA256)
	if r.Method == http.MethodHead {
		return nil
	}
	if _, err := io.Copy(w, f.Body); err != nil {
		slog.Error("stream file", "path", r.URL.Path, "error", err)
	}
	return nil
}

func (m routes) deleteVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	if err := model.Delete(r.Context(), m.Models, m.Storage, s.OrganisationID, r.PathValue("model_id"), r.PathValue("version_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
