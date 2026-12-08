package api

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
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

type createModelRequest struct {
	Name   string                `json:"name"`
	Builds []model.DeclaredBuild `json:"builds"`
}

type createVersionRequest struct {
	Name string `json:"name"`
}

func (m routes) createModel(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req createModelRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := web.ValidName(req.Name); err != nil {
		return err
	}
	created, err := model.CreateModel(r.Context(), m.Models, s.OrganisationID, req.Name, req.Builds)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusCreated, created)
	return nil
}

func (m routes) getModel(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	found, err := model.GetModel(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, found)
	return nil
}

func (m routes) listModels(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	tag, err := tagFilter(r)
	if err != nil {
		return err
	}
	models, err := model.ListModels(r.Context(), m.Models, s.OrganisationID, tag)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, models)
	return nil
}

func (m routes) deleteModel(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.DeleteModel(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) listVersions(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	versions, err := model.ListVersions(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, versions)
	return nil
}

func (m routes) createVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req createVersionRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := web.ValidName(req.Name); err != nil {
		return err
	}
	created, err := model.CreateVersion(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), req.Name)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusCreated, created)
	return nil
}

func (m routes) getVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	found, err := model.GetVersion(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), r.PathValue("version_id"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, found)
	return nil
}

func (m routes) deleteVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.DeleteVersion(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), r.PathValue("version_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) archiveCap(s serviceaccount.Authenticated) int64 {
	return *cmp.Or(s.MaxArchiveSize, &m.maxArchiveSize)
}

func (m routes) writeStarted(w http.ResponseWriter, started model.UploadStatus) {
	web.WriteJSON(w, http.StatusCreated, struct {
		ID string `json:"id"`
		signedLink
		UploadExpiresAt time.Time `json:"upload_expires_at"`
	}{started.ID, m.links.fresh(started.File), started.UploadExpiresAt})
}

func (m routes) uploadStatus(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	f := fileRef(r)
	status, err := model.UploadState(r.Context(), m.Models, s.OrganisationID, f)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, struct {
		model.UploadStatus
		signedLink
	}{status, m.links.fresh(f)})
	return nil
}

func (m routes) cancelUpload(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.Cancel(r.Context(), m.Models, s.OrganisationID, fileRef(r)); err != nil {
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
	receipt, err := model.ReceiveRange(r.Context(), m.Models, m.Storage, fileRef(r), chunk, body)
	if err != nil {
		return err
	}
	w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", receipt.Received-1))
	if receipt.Stored == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	web.WriteJSON(w, http.StatusCreated, receipt.Stored)
	return nil
}

func parseContentRange(r *http.Request) (model.Range, error) {
	invalid := fmt.Errorf("%w: Content-Range must be bytes start-end/total", web.ErrInvalidRequest)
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
		return model.Range{}, fmt.Errorf("%w: Content-Length must equal the range length", web.ErrInvalidRequest)
	}
	return chunk, nil
}

func (m routes) fetchFile(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	f, err := model.Open(r.Context(), m.Models, m.Storage, s.OrganisationID, fileRef(r))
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
