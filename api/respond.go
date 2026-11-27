package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/domain/organisation"
	"github.com/neblens/kourou/domain/serviceaccount"
)

var errInvalidRequest = errors.New("invalid request")

var statuses = []struct {
	err    error
	status int
}{
	{organisation.ErrNotFound, http.StatusNotFound},
	{organisation.ErrInvalidCap, http.StatusBadRequest},
	{serviceaccount.ErrNotFound, http.StatusNotFound},
	{model.ErrNotFound, http.StatusNotFound},
	{model.ErrAlreadyStored, http.StatusConflict},
	{model.ErrWrongOffset, http.StatusConflict},
	{model.ErrCancelled, http.StatusGone},
	{model.ErrInvalidUpload, http.StatusBadRequest},
	{model.ErrInvalidTag, http.StatusBadRequest},
	{model.ErrInvalidProfile, http.StatusBadRequest},
	{model.ErrProfileExists, http.StatusConflict},
	{model.ErrTooLarge, http.StatusRequestEntityTooLarge},
	{model.ErrChecksumMismatch, http.StatusUnprocessableEntity},
	{errInvalidRequest, http.StatusBadRequest},
	{errInvalidLink, http.StatusForbidden},
	{errBusy, http.StatusServiceUnavailable},
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	if tooLarge, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("body larger than %d bytes", tooLarge.Limit)})
		return
	}
	for _, s := range statuses {
		if errors.Is(err, s.err) {
			writeJSON(w, s.status, map[string]string{"error": err.Error()})
			return
		}
	}
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("write response", "error", err)
	}
}
