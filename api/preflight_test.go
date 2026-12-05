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
	tests := []struct {
		name string
		cfg  Config
	}{
		{"link key under 32 characters", Config{LinkKey: strings.Repeat("k", 31)}},
		{"invalid MAX_ARCHIVE_SIZE", Config{LinkKey: strings.Repeat("k", 32), MaxArchiveSize: "1MiB"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.cfg); err == nil {
				t.Fatal("New = nil, want an error")
			}
		})
	}
}
