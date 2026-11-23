package api

import (
	"strings"
	"testing"
)

func TestServerStartsWithALongAdminKey(t *testing.T) {
	if _, err := New(Config{AdminKey: strings.Repeat("k", 32)}); err != nil {
		t.Fatalf("New = %v, want nil", err)
	}
}

func TestServerRefusesToStart(t *testing.T) {
	tests := []struct {
		name     string
		adminKey string
	}{
		{"missing admin key", ""},
		{"admin key under 32 characters", strings.Repeat("k", 31)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(Config{AdminKey: tt.adminKey}); err == nil {
				t.Fatal("New = nil, want an error")
			}
		})
	}
}
