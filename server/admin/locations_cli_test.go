package admin

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/cli/kouadm/cmd"
)

var locationsHeader = []string{"ID", "NAME", "BUCKET", "REGION", "ENDPOINT", "CREATED"}

type terminal struct {
	screen   bytes.Buffer
	keyboard *os.File
	answers  []string
}

func (t *terminal) Write(p []byte) (int, error) {
	if strings.HasSuffix(string(p), ": ") && len(t.answers) > 0 {
		if _, err := t.keyboard.WriteString(t.answers[0] + "\n"); err != nil {
			return 0, err
		}
		t.answers = t.answers[1:]
	}
	return t.screen.Write(p)
}

func (o operatorCLI) typeAt(t *testing.T, answers []string, args ...string) output {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "stty"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	stdin, keyboard, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	real := os.Stdin
	os.Stdin = stdin
	defer func() {
		os.Stdin = real
		_, _ = stdin.Close(), keyboard.Close()
	}()
	var stdout bytes.Buffer
	stderr := terminal{keyboard: keyboard, answers: answers}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := cmd.Run(ctx, args, o.home, &stdout, &stderr); err != nil {
		t.Fatalf("kouadm %s: %v", strings.Join(args, " "), err)
	}
	if len(stderr.answers) != 0 {
		t.Fatalf("kouadm %s left %d answers unread, want every one asked for", strings.Join(args, " "), len(stderr.answers))
	}
	return output{stdout.String(), stderr.screen.String(), nil}
}

func TestOperatorDeclaresListsRekeysAndDeletesALocationAndNoOutputHoldsACredential(t *testing.T) {
	op := newOperator(t)
	name := newLocationName()

	created := op.typeAt(t, []string{"typed-api-id", "typed-api-secret", "typed-devices-id", "typed-devices-secret"},
		"--json", "locations", "create", name, "--bucket", "acme-models", "--region", "eu-west-3", "--endpoint", "https://s3.example")

	declared := stdoutJSON[map[string]any](t, created)
	id, createdAt := serverFields(t, declared)
	want := map[string]any{"id": id, "name": name, "bucket": "acme-models", "region": "eu-west-3", "endpoint": "https://s3.example", "created_at": createdAt}
	wantEqual(t, declared, want)
	rekeyed := op.typeAt(t, []string{"typed-fresh-id", "typed-fresh-secret"}, "--json", "locations", "set-credentials", name, "devices")
	wantEqual(t, stdoutJSON[map[string]any](t, rekeyed), want)
	listed := op.succeed(t, "locations", "list")
	wantRow(t, table(listed.stdout), locationsHeader, []string{id, name, "acme-models", "eu-west-3", "https://s3.example", tableTime(t, createdAt)})
	wantEqual(t, op.succeed(t, "locations", "delete", name), output{})
	if left := op.succeed(t, "locations", "list"); strings.Contains(left.stdout, name) {
		t.Fatalf("locations = %s, want %s deleted", left.stdout, name)
	}
	for _, out := range []output{created, rekeyed, listed} {
		if strings.Contains(out.stdout+out.stderr, "typed-") {
			t.Fatalf("output = %+v, want no credential", out)
		}
	}
}
