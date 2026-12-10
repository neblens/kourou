package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/log/noop"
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

func TestAReadOnlyOpenNeverCreatesTheStorageDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	_, err := OpenReader(Config{Driver: "fs", Dir: missing, Logs: noop.NewLoggerProvider()})

	if _, statErr := os.Stat(missing); err == nil || !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("OpenReader = %v and the directory stat = %v, want a refusal and no directory", err, statErr)
	}
}
