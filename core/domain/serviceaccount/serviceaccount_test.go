package serviceaccount

import (
	"errors"
	"testing"
)

func TestRotateRefusesAGraceOutsideZeroToSevenDaysAndAMalformedID(t *testing.T) {
	const id = "0190a7f4-0000-7000-8000-000000000000"
	tests := []struct {
		name  string
		id    string
		grace int64
		want  error
	}{
		{"negative grace", id, -1, ErrInvalidGrace},
		{"grace over 7 days", id, MaxGrace + 1, ErrInvalidGrace},
		{"malformed id", "not-a-uuid", DefaultGrace, ErrNotFound},
		{"uppercase id", "0190A7F4-0000-7000-8000-000000000000", DefaultGrace, ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := Rotate(t.Context(), nil, "0190a7f4-0000-7000-8000-000000000001", tt.id, tt.grace)

			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
}
