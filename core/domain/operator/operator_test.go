package operator

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestOperatorNamesAreProfileSafe(t *testing.T) {
	accepted := []struct {
		name  string
		value string
	}{
		{"letters", "bob"},
		{"every allowed sign", "ci.bot_1-a"},
		{"64 characters", strings.Repeat("a", 64)},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidName(tt.value); err != nil {
				t.Fatalf("ValidName(%q) = %v, want nil", tt.value, err)
			}
		})
	}
	refused := []struct {
		name  string
		value string
	}{
		{"dot", "."},
		{"dot dot", ".."},
		{"default profile file", "_default"},
		{"empty", ""},
		{"65 characters", strings.Repeat("a", 65)},
		{"outside the allowed signs", "a/b"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidName(tt.value); !errors.Is(err, ErrInvalidName) {
				t.Fatalf("ValidName(%q) = %v, want %v", tt.value, err, ErrInvalidName)
			}
		})
	}
}

func TestFingerprintIsTheHexSHA256OfTheCertificateDER(t *testing.T) {
	der := []byte("certificate")
	sum := sha256.Sum256(der)

	if got, want := Fingerprint(der), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("Fingerprint = %q, want %q", got, want)
	}
}
