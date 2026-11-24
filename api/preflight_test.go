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
	adminKey := strings.Repeat("k", 32)
	tests := []struct {
		name string
		cfg  Config
	}{
		{"missing admin key", Config{}},
		{"admin key under 32 characters", Config{AdminKey: strings.Repeat("k", 31)}},
		{"MAX_CONFIG_SIZE not a number", Config{AdminKey: adminKey, MaxConfigSize: "1MiB"}},
		{"MAX_CONFIG_SIZE under 1 MiB", Config{AdminKey: adminKey, MaxConfigSize: "1048575"}},
		{"MAX_WEIGHTS_SIZE over 9,999 × 5 GiB", Config{AdminKey: adminKey, MaxWeightsSize: "53681722490881"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.cfg); err == nil {
				t.Fatal("New = nil, want an error")
			}
		})
	}
}
