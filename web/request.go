package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxJSONBody   = 4 << 10
	maxNameLength = 64
)

type nameRequest struct {
	Name string `json:"name"`
}

func DecodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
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
	if n == "" || utf8.RuneCountInString(n) > maxNameLength || strings.TrimSpace(n) != n || strings.ContainsFunc(n, unicode.IsControl) {
		return fmt.Errorf("%w: name must be 1 to %d characters, with no control character or surrounding space", ErrInvalidRequest, maxNameLength)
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
