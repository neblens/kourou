package storage

import (
	"context"
	"testing"
)

func TestAnUnusableConfigIsRefused(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"unknown driver", Config{Driver: "ftp"}},
		{"fs without a dir", Config{Driver: "fs"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Open(context.Background(), c.cfg); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
		})
	}
}
