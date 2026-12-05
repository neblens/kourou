package api

import (
	"strings"
	"testing"
)

func TestServerStartsWithALongLinkKey(t *testing.T) {
	if _, err := New(Config{LinkKey: strings.Repeat("k", 32)}); err != nil {
		t.Fatalf("New = %v, want nil", err)
	}
}

func TestServerRefusesToStart(t *testing.T) {
	linkKey := strings.Repeat("k", 32)
	tests := []struct {
		name string
		cfg  Config
	}{
		{"missing link key", Config{}},
		{"link key under 32 characters", Config{LinkKey: strings.Repeat("k", 31)}},
		{"MAX_ARCHIVE_SIZE not a number", Config{LinkKey: linkKey, MaxArchiveSize: "1MiB"}},
		{"MAX_ARCHIVE_SIZE under 1 MiB", Config{LinkKey: linkKey, MaxArchiveSize: "1048575"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.cfg); err == nil {
				t.Fatal("New = nil, want an error")
			}
		})
	}
}
