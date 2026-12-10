package admin

import (
	"net/http"
	"time"

	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/server/common/web"
)

func (a routes) usage(w http.ResponseWriter, r *http.Request) error {
	month, err := organisation.ParseMonth(r.URL.Query().Get("month"), time.Now())
	if err != nil {
		return err
	}
	var usage any
	if id := r.PathValue("org_id"); id != "" {
		usage, err = organisation.FindUsage(r.Context(), a.Organisations, id, month)
	} else {
		usage, err = a.Organisations.Usage(r.Context(), month)
	}
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, usage)
	return nil
}
