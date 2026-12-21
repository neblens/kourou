package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/server/common/web"
)

const diagnosticTimeout = 5 * time.Second

func withDeadline(timeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a routes) diagnose(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	d := install.Diagnostic{Version: a.Version}
	schema, err := a.Install.SchemaVersion(ctx)
	d.Schema = schema
	if err == nil {
		var counts install.Counts
		if counts, err = a.Install.Counts(ctx); err == nil {
			d.Counts = &counts
		}
	}
	d.Database.Healthy = err == nil
	if err != nil {
		d.Database.Reason = err.Error()
	}
	web.WriteJSON(w, r, http.StatusOK, d)
	return nil
}
