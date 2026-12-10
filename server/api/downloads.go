package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/telemetry"
	"github.com/neblens/kourou/server/common/web"
)

func (m routes) serveFile() http.Handler {
	byKey := m.authed(m.limits.transfer, func(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
		return m.fetchFile(w, r, s.OrganisationID)
	})
	byLink := requireSignedLink(m.downloadLinks, func(w http.ResponseWriter, r *http.Request) error {
		return m.fetchFile(w, r, r.URL.Query().Get("org"))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("signature") {
			byLink.ServeHTTP(w, r)
			return
		}
		byKey.ServeHTTP(w, r)
	})
}

func (m routes) fetchFile(w http.ResponseWriter, r *http.Request, organisationID string) error {
	d, err := model.Open(r.Context(), m.Models, m.Storage, organisationID, fileRef(r), func(b model.Build) error {
		if r.Method == http.MethodHead || matchesETag(r.Header.Get("If-None-Match"), etag(b.SHA256)) {
			return nil
		}
		now := m.downloads.now()
		unsaved := m.downloads.unsaved(model.MonthlyDownload{OrganisationID: organisationID, Month: organisation.MonthOf(now)})
		return model.CheckDownloadLimit(r.Context(), m.Models, organisationID, now, unsaved)
	})
	if err != nil {
		return err
	}
	defer func() {
		if err := d.Body.Close(); err != nil {
			telemetry.Error(r.Context(), m.logger, "close file", attribute.String("path", r.URL.Path), telemetry.ErrorAttr(err))
		}
	}()
	// A device resumes from one offset, so a request for several ranges gets the whole file.
	if strings.Contains(r.Header.Get("Range"), ",") {
		r.Header.Del("Range")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Kourou-Sha256", d.SHA256)
	w.Header().Set("ETag", etag(d.SHA256))
	counted := &countedWriter{ResponseWriter: idleTimeoutWriter{w, http.NewResponseController(w), m.idleTimeout}, downloads: m.downloads, organisationID: organisationID}
	out := &rangeErrorWriter{ResponseWriter: counted, request: r}
	http.ServeContent(out, r, "", d.CreatedAt, loggedBody{d.Body, r.Context(), m.logger, r.URL.Path})
	return nil
}

func etag(sha256 string) string {
	return `"` + sha256 + `"`
}

func matchesETag(ifNoneMatch, etag string) bool {
	for candidate := range strings.SplitSeq(ifNoneMatch, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

type countedWriter struct {
	http.ResponseWriter
	downloads      *downloadTally
	organisationID string
	status         int
}

func (w *countedWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *countedWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if w.status == http.StatusOK || w.status == http.StatusPartialContent {
		w.downloads.add(w.organisationID, n)
	}
	return n, err
}

type idleTimeoutWriter struct {
	http.ResponseWriter
	conn    *http.ResponseController
	timeout time.Duration
}

func (w idleTimeoutWriter) Write(p []byte) (int, error) {
	if err := w.conn.SetWriteDeadline(time.Now().Add(w.timeout)); err != nil {
		return 0, err
	}
	return w.ResponseWriter.Write(p)
}

type rangeErrorWriter struct {
	http.ResponseWriter
	request *http.Request
	refused bool
}

func (w *rangeErrorWriter) WriteHeader(status int) {
	if status != http.StatusRequestedRangeNotSatisfiable {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.refused = true
	web.WriteJSON(w.ResponseWriter, w.request, status, map[string]string{"error": "range not satisfiable"})
}

func (w *rangeErrorWriter) Write(p []byte) (int, error) {
	if w.refused {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

type loggedBody struct {
	io.ReadSeekCloser
	ctx    context.Context
	logger log.Logger
	path   string
}

func (b loggedBody) Read(p []byte) (int, error) {
	n, err := b.ReadSeekCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && b.ctx.Err() == nil {
		telemetry.Error(b.ctx, b.logger, "stream file", attribute.String("path", b.path), telemetry.ErrorAttr(err))
	}
	return n, err
}
