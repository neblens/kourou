package cmd

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestALocationMistypedOnTheCommandLineIsRefusedBeforeAnyKeyIsAskedFor(t *testing.T) {
	home := newComposeInstall(t).home
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"a bad name", []string{"create", "Acme", "--bucket", "acme-models"}, "name"},
		{"no bucket", []string{"create", "acme-eu"}, "bucket"},
		{"a bad endpoint", []string{"create", "acme-eu", "--bucket", "acme-models", "--endpoint", "s3.example"}, "endpoint"},
		{"an unknown process", []string{"set-credentials", "acme-eu", "admin"}, "api or devices"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asked := errors.New("a key was asked for")
			ask := func(context.Context, []string, string, []string, io.Reader, io.Writer, io.Writer) error { return asked }
			s := &session{home: home, stdout: io.Discard, stderr: io.Discard, run: ask}

			err := execute(t.Context(), s, append([]string{"--profile", "admin", "locations"}, tt.args...))

			if err == nil || errors.Is(err, asked) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q before any prompt", err, tt.want)
			}
		})
	}
}
