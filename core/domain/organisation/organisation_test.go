package organisation

import (
	"strconv"
	"testing"
)

func TestDefaultCapIsReadFromItsSetting(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int64
	}{
		{"unset", "", 2 << 30},
		{"a number of bytes", "1048576", 1 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDefaultCap(tt.value)

			if err != nil || got != tt.want {
				t.Fatalf("ParseDefaultCap(%q) = %d, %v, want %d", tt.value, got, err, tt.want)
			}
		})
	}
}

func TestInvalidDefaultCapsAreRefused(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{"not a number", "1MiB"},
		{"under 1 MiB", "1048575"},
		{"over 9,999 × 5 GiB", strconv.Itoa(MaxFileCap + 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseDefaultCap(tt.value); err == nil {
				t.Fatalf("ParseDefaultCap(%q) = nil error, want one", tt.value)
			}
		})
	}
}
