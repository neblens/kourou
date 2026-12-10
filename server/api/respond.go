package api

import (
	"errors"
	"net/http"

	"github.com/neblens/kourou/server/common/web"
)

func fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errInvalidLink):
		web.WriteJSON(w, r, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, errBusy):
		web.WriteJSON(w, r, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	default:
		web.Fail(w, r, err)
	}
}
