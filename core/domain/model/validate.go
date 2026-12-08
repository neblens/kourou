package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"uuid"
)

func validID(id string) bool {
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
