package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/server/common/links"
)

var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEmptyBody      = fmt.Errorf("%w: expected a JSON object", ErrInvalidRequest)
)

var statuses = []struct {
	err    error
	status int
}{
	{organization.ErrNotFound, http.StatusNotFound},
	{organization.ErrInvalidCap, http.StatusBadRequest},
	{organization.ErrInvalidLimit, http.StatusBadRequest},
	{organization.ErrInvalidMonth, http.StatusBadRequest},
	{organization.ErrHasBuilds, http.StatusConflict},
	{serviceaccount.ErrNotFound, http.StatusNotFound},
	{serviceaccount.ErrInvalidGrace, http.StatusBadRequest},
	{model.ErrNotFound, http.StatusNotFound},
	{model.ErrAlreadyStored, http.StatusConflict},
	{model.ErrWrongOffset, http.StatusConflict},
	{model.ErrChunkInProgress, http.StatusConflict},
	{model.ErrLocationChanged, http.StatusConflict},
	{model.ErrBuildExists, http.StatusConflict},
	{model.ErrModelNameTaken, http.StatusConflict},
	{model.ErrVersionNameTaken, http.StatusConflict},
	{model.ErrVersionProtected, http.StatusConflict},
	{model.ErrCanceled, http.StatusGone},
	{model.ErrInvalidUpload, http.StatusBadRequest},
	{model.ErrInvalidTag, http.StatusBadRequest},
	{model.ErrInvalidBuilds, http.StatusBadRequest},
	{model.ErrInvalidName, http.StatusBadRequest},
	{model.ErrInvalidPage, http.StatusBadRequest},
	{model.ErrInvalidLifetime, http.StatusBadRequest},
	{model.ErrTooLarge, http.StatusRequestEntityTooLarge},
	{model.ErrStorageLimit, http.StatusRequestEntityTooLarge},
	{model.ErrDownloadLimit, http.StatusTooManyRequests},
	{model.ErrChecksumMismatch, http.StatusUnprocessableEntity},
	{model.ErrInvalidIdempotencyKey, http.StatusBadRequest},
	{model.ErrIdempotencyKeyReused, http.StatusUnprocessableEntity},
	{subscription.ErrNotFound, http.StatusNotFound},
	{subscription.ErrInvalidSubscription, http.StatusBadRequest},
	{subscription.ErrInvalidRetries, http.StatusBadRequest},
	{subscription.ErrInvalidReplay, http.StatusBadRequest},
	{location.ErrInvalid, http.StatusBadRequest},
	{location.ErrNotFound, http.StatusNotFound},
	{location.ErrNameTaken, http.StatusConflict},
	{location.ErrUnprotected, http.StatusConflict},
	{location.ErrInUse, http.StatusConflict},
	{operator.ErrInvalidName, http.StatusBadRequest},
	{operator.ErrInvalidCertificate, http.StatusBadRequest},
	{operator.ErrUnknownAfter, http.StatusBadRequest},
	{operator.ErrNotFound, http.StatusNotFound},
	{operator.ErrConflict, http.StatusConflict},
	{operator.ErrRevoked, http.StatusConflict},
	{operator.ErrSelfRevoke, http.StatusConflict},
	{operator.ErrNotSelf, http.StatusForbidden},
	{operator.ErrUnauthenticated, http.StatusUnauthorized},
	{ErrInvalidRequest, http.StatusBadRequest},
	{links.ErrInvalid, http.StatusForbidden},
	{errRateLimited, http.StatusTooManyRequests},
}

type retryable interface {
	error
	RetryAfter() time.Duration
}

func Fail(w http.ResponseWriter, r *http.Request, err error) {
	if tooLarge, ok := errors.AsType[*http.MaxBytesError](err); ok {
		WriteJSON(w, r, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("body larger than %d bytes", tooLarge.Limit)})
		return
	}
	if unfinished, ok := errors.AsType[*model.UnfinishedBuildError](err); ok {
		WriteJSON(w, r, http.StatusConflict, map[string]string{"error": err.Error(), "build_id": unfinished.BuildID})
		return
	}
	if errors.Is(err, location.ErrUnavailable) {
		recordFailure(r, err)
		WriteJSON(w, r, http.StatusServiceUnavailable, map[string]string{"error": "storage location unavailable, retry later"})
		return
	}
	if waiting, ok := errors.AsType[retryable](err); ok {
		SetRetryAfter(w, waiting.RetryAfter())
	}
	for _, s := range statuses {
		if errors.Is(err, s.err) {
			WriteJSON(w, r, s.status, map[string]string{"error": err.Error()})
			return
		}
	}
	recordFailure(r, err)
	WriteJSON(w, r, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}

func recordFailure(r *http.Request, err error) {
	if x, ok := r.Context().Value(exchangeKey{}).(*exchange); ok {
		x.failure = err
	}
}

func NotFound(w http.ResponseWriter, r *http.Request) {
	Fail(w, r, model.ErrNotFound)
}

func WriteJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		Fail(w, r, fmt.Errorf("encode response: %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}
