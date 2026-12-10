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
	d, err := model.Open(r.Context(), m.Models, m.Storage, organisationID, fileRef(r))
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
	w.Header().Set("ETag", `"`+d.SHA256+`"`)
	out := &rangeErrorWriter{ResponseWriter: idleTimeoutWriter{w, http.NewResponseController(w), m.idleTimeout}, request: r}
	http.ServeContent(out, r, "", d.CreatedAt, loggedBody{d.Body, r.Context(), m.logger, r.URL.Path})
	return nil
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
