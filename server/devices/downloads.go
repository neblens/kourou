package devices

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
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/telemetry"
	"github.com/neblens/kourou/server/common/links"
	"github.com/neblens/kourou/server/common/web"
)

func (m routes) serveFile(w http.ResponseWriter, r *http.Request) error {
	l, err := m.verifier.Check(r.Context(), links.Download, fileRef(r), r.URL.Query(), time.Now())
	if err != nil {
		return err
	}
	d, err := model.Open(r.Context(), m.Downloads, m.Storage, l.OrganizationID, l.File)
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
	counted := &countedWriter{ResponseWriter: idleTimeoutWriter{w, http.NewResponseController(w), m.idleTimeout}, request: r, usage: m.Downloads, tally: m.tally, organizationID: l.OrganizationID, tags: d.Tags, open: d.Open}
	out := &rangeErrorWriter{ResponseWriter: counted, request: r}
	http.ServeContent(out, r, "", d.CreatedAt, unlessRefused{loggedBody{d.Body, r.Context(), m.logger, r.URL.Path}, counted})
	return nil
}

func etag(sha256 string) string {
	return `"` + sha256 + `"`
}

var errRefused = errors.New("download refused before its first byte")

type countedWriter struct {
	http.ResponseWriter
	request        *http.Request
	usage          model.DownloadUsageReader
	tally          *downloadTally
	organizationID string
	tags           map[string]string
	open           func() error
	status         int
	refused        bool
}

func (w *countedWriter) WriteHeader(status int) {
	if w.sendsBytes(status) {
		err := w.checkLimit()
		if err == nil {
			err = w.open()
		}
		if err != nil {
			w.refused = true
			for _, name := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag", "Kourou-Sha256"} {
				w.Header().Del(name)
			}
			web.Fail(w.ResponseWriter, w.request, err)
			return
		}
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *countedWriter) sendsBytes(status int) bool {
	return w.request.Method != http.MethodHead && (status == http.StatusOK || status == http.StatusPartialContent)
}

func (w *countedWriter) checkLimit() error {
	now := w.tally.now()
	unsaved := w.tally.unsaved(model.MonthlyDownload{OrganizationID: w.organizationID, Month: organization.MonthOf(now)})
	return model.CheckDownloadLimit(w.request.Context(), w.usage, w.organizationID, now, unsaved)
}

func (w *countedWriter) Write(p []byte) (int, error) {
	if w.refused {
		return 0, errRefused
	}
	n, err := w.ResponseWriter.Write(p)
	if w.status == http.StatusOK || w.status == http.StatusPartialContent {
		w.tally.add(w.organizationID, w.tags, n)
	}
	return n, err
}

type unlessRefused struct {
	io.ReadSeeker
	w *countedWriter
}

func (b unlessRefused) Read(p []byte) (int, error) {
	if b.w.refused {
		return 0, errRefused
	}
	return b.ReadSeeker.Read(p)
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
