package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"uuid"
)

func validPage(after string, limit int) error {
	if (after != "" && !ValidID(after)) || limit < 1 {
		return ErrInvalidPage
	}
	return nil
}

func ValidID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

func parseSHA256(s string) (string, error) {
	s = strings.ToLower(s)
	if b, err := hex.DecodeString(s); err != nil || len(b) != sha256.Size {
		return "", fmt.Errorf("%w: checksum must be %d hex characters of SHA-256", ErrInvalidUpload, 2*sha256.Size)
	}
	return s, nil
}

func parseRuntime(sentinel error, runtime string) (string, error) {
	if runtime == "onnx" {
		runtime = "onnxruntime"
	}
	return runtime, oneOf(sentinel, "runtime", runtime, runtimes)
}

func oneOf(sentinel error, field, v string, allowed []string) error {
	if !slices.Contains(allowed, v) {
		return fmt.Errorf("%w: %s must be one of %s", sentinel, field, strings.Join(allowed, ", "))
	}
	return nil
}
