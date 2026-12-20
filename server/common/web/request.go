package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

const (
	maxJSONBody   = 4 << 10
	maxNameLength = 64
)

type nameRequest struct {
	Name string `json:"name"`
}

func DecodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return DecodeJSONUpTo(w, r, v, maxJSONBody)
}

func DecodeJSONUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return ErrEmptyBody
		}
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			return err
		}
		return fmt.Errorf("%w: expected a JSON object with only the documented fields", ErrInvalidRequest)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: data after the JSON object", ErrInvalidRequest)
	}
	return nil
}

func ValidName(n string) error {
	if n == "" || utf8.RuneCountInString(n) > maxNameLength || strings.TrimSpace(n) != n || strings.ContainsFunc(n, model.Invisible) {
		return fmt.Errorf("%w: name must be 1 to %d characters, with no control character, bidi control, zero-width space or surrounding space", ErrInvalidRequest, maxNameLength)
	}
	return nil
}

func DecodeName(w http.ResponseWriter, r *http.Request) (string, error) {
	var req nameRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		return "", err
	}
	return req.Name, ValidName(req.Name)
}

func ParseLimit(field string, raw json.RawMessage) (*int64, error) {
	if raw == nil {
		return nil, nil
	}
	var limit *int64
	if err := json.Unmarshal(raw, &limit); err != nil || limit == nil {
		return nil, fmt.Errorf("%w: %s must be a number of bytes, or -1 for unlimited", ErrInvalidRequest, field)
	}
	if err := organization.ValidLimit(*limit); err != nil {
		return nil, fmt.Errorf("%s: %w", field, err)
	}
	return limit, nil
}
