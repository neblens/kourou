package api

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

const (
	idleTimeout        = time.Minute
	idempotencyKey     = "Idempotency-Key"
	maxCreateModelBody = 64 << 10
)

var contentRange = regexp.MustCompile(`^bytes (\d+)-(\d+)/(\d+)$`)

type chunkBody struct {
	io.ReadCloser
	conn     *http.ResponseController
	idle     time.Duration
	start    time.Time
	received int64
	deadline func(time.Time, int64) time.Time
}

func (b *chunkBody) Read(p []byte) (int, error) {
	deadline := time.Now().Add(b.idle)
	if behind := b.deadline(b.start, b.received); behind.Before(deadline) {
		deadline = behind
	}
	if err := b.conn.SetReadDeadline(deadline); err != nil {
		return 0, err
	}
	n, err := b.ReadCloser.Read(p)
	b.received += int64(n)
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
	Tags   tagList               `json:"tags"`
}

type createVersionRequest struct {
	Name string `json:"name"`
}

type updateVersionRequest struct {
	Protected *bool `json:"protected"`
}

func (m routes) formats(w http.ResponseWriter, r *http.Request, _ serviceaccount.Authenticated) error {
	web.WriteJSON(w, r, http.StatusOK, model.SupportedFormats())
	return nil
}

func (m routes) createModel(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req createModelRequest
	if err := web.DecodeJSONUpTo(w, r, &req, maxCreateModelBody); err != nil {
		return err
	}
	created, err := model.CreateModel(r.Context(), m.Models, s.OrganizationID, req.Name, req.Builds, req.Tags, r.Header.Get(idempotencyKey))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, created)
	return nil
}

func (m routes) getModel(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	found, err := model.GetModel(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, found)
	return nil
}

func (m routes) addDeclaredBuild(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	added, err := model.AddDeclaredBuild(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id"), r.PathValue("runtime"), r.PathValue("quantization"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, added)
	return nil
}

func (m routes) deleteDeclaredBuild(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	left, err := model.DeleteDeclaredBuild(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id"), r.PathValue("runtime"), r.PathValue("quantization"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, left)
	return nil
}

func (m routes) listModels(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	tag, err := tagFilter(r)
	if err != nil {
		return err
	}
	return web.WritePage(w, r, model.ValidID, func(m model.Model) string { return m.ID }, func(after string, limit int) ([]model.Model, error) {
		return model.ListModels(r.Context(), m.Models, s.OrganizationID, tag, after, limit)
	})
}

func (m routes) deleteModel(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.DeleteModel(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) listVersions(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	return web.WritePage(w, r, model.ValidID, func(v model.Version) string { return v.ID }, func(after string, limit int) ([]model.Version, error) {
		return model.ListVersions(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id"), after, limit)
	})
}

func (m routes) createVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req createVersionRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	created, err := model.CreateVersion(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id"), req.Name, r.Header.Get(idempotencyKey))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, created)
	return nil
}

func (m routes) getVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	found, err := model.GetVersion(r.Context(), m.Models, s.OrganizationID, fileRef(r))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, found)
	return nil
}

func (m routes) updateVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req updateVersionRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.Protected == nil {
		return fmt.Errorf("%w: protected must be true or false", web.ErrInvalidRequest)
	}
	updated, err := model.ProtectVersion(r.Context(), m.Models, s.OrganizationID, fileRef(r), *req.Protected)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, updated)
	return nil
}

func (m routes) deleteVersion(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.DeleteVersion(r.Context(), m.Models, s.OrganizationID, fileRef(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) fileCap(s serviceaccount.Authenticated) int64 {
	return *cmp.Or(s.MaxFileSize, &m.maxFileSize)
}

func (m routes) writeUpload(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated, code int, u model.UploadStatus) {
	web.WriteJSON(w, r, code, struct {
		model.UploadStatus
		signedLink
	}{u, m.uploadLink(s, u.File)})
}

func (m routes) uploadStatus(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	status, err := model.UploadState(r.Context(), m.Models, s.OrganizationID, fileRef(r))
	if err != nil {
		return err
	}
	m.writeUpload(w, r, s, http.StatusOK, status)
	return nil
}

func (m routes) cancelUpload(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.Cancel(r.Context(), m.Models, s.OrganizationID, fileRef(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) receiveChunk(w http.ResponseWriter, r *http.Request) error {
	chunk, err := parseContentRange(r)
	if err != nil {
		return err
	}
	start := time.Now()
	until := m.chunkDeadline(start, chunk.Len())
	body := http.MaxBytesReader(w, &chunkBody{ReadCloser: r.Body, conn: http.NewResponseController(w), idle: m.idleTimeout, start: start, deadline: m.chunkDeadline}, chunk.Len())
	receipt, err := model.ReceiveRange(r.Context(), m.Logs, m.Models, m.Storage, m.Keys, fileRef(r), chunk, until, body)
	if err != nil {
		return err
	}
	w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", receipt.Received-1))
	if receipt.Stored == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	web.WriteJSON(w, r, http.StatusCreated, receipt.Stored)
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
