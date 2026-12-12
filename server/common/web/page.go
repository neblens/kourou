package web

import (
	"fmt"
	"net/http"
	"strconv"
)

const (
	DefaultPageSize = 100
	MaxPageSize     = 1000
)

type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

func WritePage[T any](w http.ResponseWriter, r *http.Request, validAfter func(string) bool, key func(T) string, list func(after string, limit int) ([]T, error)) error {
	after, limit, err := parsePage(r, validAfter)
	if err != nil {
		return err
	}
	rows, err := list(after, limit+1)
	if err != nil {
		return err
	}
	page := Page[T]{Items: rows}
	if len(rows) > limit {
		page = Page[T]{Items: rows[:limit], Next: key(rows[limit-1])}
	}
	WriteJSON(w, r, http.StatusOK, page)
	return nil
}

func parsePage(r *http.Request, validAfter func(string) bool) (after string, limit int, err error) {
	query := r.URL.Query()
	limit = DefaultPageSize
	if query.Has("limit") {
		if limit, err = strconv.Atoi(query.Get("limit")); err != nil || limit < 1 {
			return "", 0, fmt.Errorf("%w: limit must be a whole number of at least 1", ErrInvalidRequest)
		}
	}
	after = query.Get("after")
	if query.Has("after") && !validAfter(after) {
		return "", 0, fmt.Errorf("%w: after must be the next key of a previous page", ErrInvalidRequest)
	}
	return after, min(limit, MaxPageSize), nil
}
