package api

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/domain/serviceaccount"
)

const (
	maxConcurrentUploads = 8
	uploadIdleTimeout    = time.Minute
	uploadRetryAfter     = "10"
)

var errBusy = errors.New("too many uploads in progress, retry later")

var contentRange = regexp.MustCompile(`^bytes (\d+)-(\d+)/(\d+)$`)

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
	Name           string `json:"name"`
	ConfigSHA256   string `json:"config_sha256"`
	WeightsSHA256  string `json:"weights_sha256"`
	ConfigSize     int64  `json:"config_size"`
	WeightsSize    int64  `json:"weights_size"`
	UploadLifetime int64  `json:"upload_lifetime"`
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
	tag, err := tagFilter(r)
	if err != nil {
		return err
	}
	models, err := model.ListModels(r.Context(), m.Models, s.OrganisationID, tag)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, models)
	return nil
}

func (m routes) deleteModel(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	if err := model.DeleteModel(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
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
	req := startUploadRequest{UploadLifetime: model.DefaultUploadLifetime}
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := validName(req.Name); err != nil {
		return err
	}
	o, err := m.Organisations.ByID(r.Context(), s.OrganisationID)
	if err != nil {
		return err
	}
	o = m.withCaps(o)
	modelID := r.PathValue("model_id")
	v := model.Version{Name: req.Name, ConfigSHA256: req.ConfigSHA256, WeightsSHA256: req.WeightsSHA256, ConfigSize: req.ConfigSize, WeightsSize: req.WeightsSize}
	started, err := model.StartUpload(r.Context(), m.Models, m.Storage, s.OrganisationID, modelID, v, model.Caps{Config: *o.MaxConfigSize, Weights: *o.MaxWeightsSize}, req.UploadLifetime)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, struct {
		ID string `json:"id"`
		signedLinks
		UploadExpiresAt time.Time `json:"upload_expires_at"`
	}{started.VersionID, m.links.fresh(modelID, started.VersionID), started.UploadExpiresAt})
	return nil
}

func (m routes) uploadStatus(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	modelID := r.PathValue("model_id")
	status, err := model.UploadState(r.Context(), m.Models, s.OrganisationID, modelID, r.PathValue("version_id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		model.UploadStatus
		signedLinks
	}{status, m.links.fresh(modelID, status.VersionID)})
	return nil
}

func (m routes) cancelUpload(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	if err := model.Cancel(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), r.PathValue("version_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) receiveChunk(w http.ResponseWriter, r *http.Request) error {
	select {
	case m.uploads <- struct{}{}:
		defer func() { <-m.uploads }()
	default:
		w.Header().Set("Retry-After", uploadRetryAfter)
		return errBusy
	}
	chunk, err := parseContentRange(r)
	if err != nil {
		return err
	}
	body := http.MaxBytesReader(w, idleTimeoutBody{r.Body, http.NewResponseController(w)}, chunk.Len())
	receipt, err := model.ReceiveRange(r.Context(), m.Models, m.Storage, r.PathValue("model_id"), r.PathValue("version_id"), r.PathValue("file"), chunk, body)
	if err != nil {
		return err
	}
	w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", receipt.Received-1))
	if !receipt.Stored {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	writeJSON(w, http.StatusCreated, receipt.Version)
	return nil
}

func parseContentRange(r *http.Request) (model.Range, error) {
	invalid := fmt.Errorf("%w: Content-Range must be bytes start-end/total", errInvalidRequest)
	m := contentRange.FindStringSubmatch(r.Header.Get("Content-Range"))
	if m == nil {
		return model.Range{}, invalid
	}
	var n [3]int64
	for i, digits := range m[1:] {
		var err error
		if n[i], err = strconv.ParseInt(digits, 10, 64); err != nil {
			return model.Range{}, invalid
		}
	}
	chunk := model.Range{Start: n[0], End: n[1], Total: n[2]}
	if chunk.End < chunk.Start || chunk.End >= chunk.Total {
		return model.Range{}, invalid
	}
	if r.ContentLength != chunk.Len() {
		return model.Range{}, fmt.Errorf("%w: Content-Length must equal the range length", errInvalidRequest)
	}
	return chunk, nil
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
	if err := model.Delete(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), r.PathValue("version_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
