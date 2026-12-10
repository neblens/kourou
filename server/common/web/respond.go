package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/domain/subscription"
)

var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEmptyBody      = fmt.Errorf("%w: expected a JSON object", ErrInvalidRequest)
)

var statuses = []struct {
	err    error
	status int
}{
	{organisation.ErrNotFound, http.StatusNotFound},
	{organisation.ErrInvalidCap, http.StatusBadRequest},
	{organisation.ErrInvalidStorageLimit, http.StatusBadRequest},
	{serviceaccount.ErrNotFound, http.StatusNotFound},
	{model.ErrNotFound, http.StatusNotFound},
	{model.ErrAlreadyStored, http.StatusConflict},
	{model.ErrWrongOffset, http.StatusConflict},
	{model.ErrBuildExists, http.StatusConflict},
	{model.ErrModelNameTaken, http.StatusConflict},
	{model.ErrVersionNameTaken, http.StatusConflict},
	{model.ErrCancelled, http.StatusGone},
	{model.ErrInvalidUpload, http.StatusBadRequest},
	{model.ErrInvalidTag, http.StatusBadRequest},
	{model.ErrInvalidBuilds, http.StatusBadRequest},
	{model.ErrInvalidName, http.StatusBadRequest},
	{model.ErrInvalidLifetime, http.StatusBadRequest},
	{model.ErrTooLarge, http.StatusRequestEntityTooLarge},
	{model.ErrStorageLimit, http.StatusRequestEntityTooLarge},
	{model.ErrChecksumMismatch, http.StatusUnprocessableEntity},
	{subscription.ErrNotFound, http.StatusNotFound},
	{subscription.ErrInvalidSubscription, http.StatusBadRequest},
	{ErrInvalidRequest, http.StatusBadRequest},
	{errRateLimited, http.StatusTooManyRequests},
}

func Fail(w http.ResponseWriter, r *http.Request, err error) {
	if tooLarge, ok := errors.AsType[*http.MaxBytesError](err); ok {
		WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("body larger than %d bytes", tooLarge.Limit)})
		return
	}
	if unfinished, ok := errors.AsType[*model.UnfinishedBuildError](err); ok {
		WriteJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "build_id": unfinished.BuildID})
		return
	}
	for _, s := range statuses {
		if errors.Is(err, s.err) {
			WriteJSON(w, s.status, map[string]string{"error": err.Error()})
			return
		}
	}
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}

func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("write response", "error", err)
	}
}
