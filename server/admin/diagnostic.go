package admin

import (
	"context"
	"net/http"
	"sync"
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
	var storage install.Check
	var wg sync.WaitGroup
	wg.Go(func() { storage = checkStorage(ctx, a.Storage) })
	d := a.diagnoseDatabase(ctx)
	wg.Wait()
	d.Storage = storage
	web.WriteJSON(w, r, http.StatusOK, d)
	return nil
}

func (a routes) diagnoseDatabase(ctx context.Context) install.Diagnostic {
	d := install.Diagnostic{Version: a.Version}
	schema, err := a.Install.SchemaVersion(ctx)
	d.Schema = schema
	var counts install.Counts
	if err == nil {
		counts, err = a.Install.Counts(ctx)
	}
	var lateness install.Lateness
	if err == nil {
		lateness, err = a.Install.Lateness(ctx, time.Now().Add(-install.LateAfter))
	}
	var instances []install.Instance
	if err == nil {
		instances, err = a.Install.Instances(ctx, time.Now().Add(-install.LateAfter))
	}
	if err != nil {
		d.Database.Reason = err.Error()
		return d
	}
	background := lateness.Background()
	d.Database.Healthy, d.Counts, d.Background, d.Instances = true, &counts, &background, instances
	d.MasterKey, d.StorageLocations = install.MasterKeyOf(instances), install.LocationsOf(instances)
	return d
}

func checkStorage(ctx context.Context, check func(context.Context) error) install.Check {
	if check == nil {
		return install.Check{Reason: "set ADMIN_STORAGE_DRIVER to check the storage"}
	}
	if err := check(ctx); err != nil {
		return install.Check{Reason: err.Error()}
	}
	return install.Check{Healthy: true}
}
