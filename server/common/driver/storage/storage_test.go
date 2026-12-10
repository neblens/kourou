package storage

import (
	"context"
	"strings"
	"testing"
)

func TestAnUnusableConfigIsRefused(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"unknown driver", Config{Driver: "ftp"}, "storage driver"},
		{"fs without a dir", Config{Driver: "fs"}, "storage directory"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Open(context.Background(), c.cfg); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want a refusal naming %s", err, c.want)
			}
		})
	}
}
