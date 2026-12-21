package organization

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

func TestDefaultPendingNotificationsIsReadFromItsSetting(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int
	}{
		{"unset", "", 100},
		{"a whole number", "500", 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDefaultPendingNotifications(tt.value)

			if err != nil || got != tt.want {
				t.Fatalf("ParseDefaultPendingNotifications(%q) = %d, %v, want %d", tt.value, got, err, tt.want)
			}
		})
	}
}

func TestInvalidDefaultPendingNotificationsAreRefused(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{"under 100", "99"},
		{"not a number", "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseDefaultPendingNotifications(tt.value); err == nil {
				t.Fatalf("ParseDefaultPendingNotifications(%q) = nil error, want one", tt.value)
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
		{"over 9,999 × 4 GiB", strconv.Itoa(9_999*(4<<30) + 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseDefaultCap(tt.value); err == nil {
				t.Fatalf("ParseDefaultCap(%q) = nil error, want one", tt.value)
			}
		})
	}
}
