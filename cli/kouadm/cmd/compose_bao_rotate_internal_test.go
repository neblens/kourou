package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type rotation struct {
	fakeDocker
	failing string
	steps   []string
	seen    []string
}

func (r *rotation) run(ctx context.Context, env []string, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	r.seen = append(r.seen, slices.Concat(env, args)...)
	step, answer := "", ""
	switch {
	case slices.Contains(args, createRewrapToken):
		step, answer = "token "+args[len(args)-1], "s.rewrap\n"
	case slices.Contains(args, saveOpenBao):
		step, answer = "copy before", "before"
		if slices.Contains(r.steps, "copy before") {
			step, answer = "copy after", "after"
		}
	case slices.Contains(args, rotateMasterKey):
		step = "rotate"
	case slices.Contains(args, "rewrap"):
		step, answer = "rewrap with "+strings.Join(env, " "), "rewrapped: 2 build keys, 1 subscription secrets\n"
	default:
		return r.fakeDocker.run(ctx, env, name, args, stdin, stdout, stderr)
	}
	if stdin != nil {
		input, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		if string(input) != "s.root\n" {
			step += " without the root token"
		}
	}
	r.steps = append(r.steps, step)
	if r.failing != "" && strings.HasPrefix(step, r.failing) {
		_, _ = io.WriteString(stdout, "cut")
		return errors.New("exit status 2")
	}
	_, err := io.WriteString(stdout, answer)
	return err
}

func snapshots(t *testing.T, dir string) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.snap"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		found[filepath.Base(path)] = string(data)
	}
	return found
}

func TestBaoRotateCopiesOpenBaoOnBothSidesOfTheRotationThenRewrapsAndLeaksNoToken(t *testing.T) {
	dir, _ := newBackupProject(t)
	docker := &rotation{fakeDocker: fakeDocker{config: encryptedProject}}

	out, err := runComposeWith(t, docker.run, strings.NewReader("s.root\n"), io.Discard, "bao", "rotate", dir)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"token kourou-rewrap", "copy before", "rotate", "copy after", "rewrap with MIGRATE_MASTER_KEY_TOKEN=s.rewrap"}; !slices.Equal(docker.steps, want) {
		t.Fatalf("steps = %q, want %q", docker.steps, want)
	}
	if got, want := snapshots(t, dir), map[string]string{copiedName: "after"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("copies in the folder = %q, want %q", got, want)
	}
	if info, err := os.Stat(filepath.Join(dir, copiedName)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("copy = %v, %v, want it readable by its owner alone", info, err)
	}
	if !strings.Contains(out, "rewrapped: 2 build keys, 1 subscription secrets\n") || !strings.Contains(out, "kouadm compose backup "+dir) {
		t.Fatalf("output = %q, want what was rewrapped and the backup to take next", out)
	}
	env, err := os.ReadFile(filepath.Join(dir, envName))
	if err != nil {
		t.Fatal(err)
	}
	if visible := strings.Join(docker.seen, "\n") + out + string(env); strings.Contains(visible, "s.root") || strings.Count(visible, "s.rewrap") != 1 {
		t.Fatalf("a token leaked in %q", visible)
	}
}

func TestBaoRotateWorksOnAnInstallSetUpBeforeTheAdminProcessUsedTheMasterKey(t *testing.T) {
	dir, _ := newBackupProject(t)
	docker := &rotation{fakeDocker: fakeDocker{config: setUpBeforeAdminKey}}

	_, err := runComposeWith(t, docker.run, strings.NewReader("s.root\n"), io.Discard, "bao", "rotate", dir)

	if err != nil || !slices.Contains(docker.steps, "rotate") {
		t.Fatalf("rotate = %v after %q, want the master key rotated", err, docker.steps)
	}
}

func TestBaoRotateThatFailsNeverGoesFurtherAndKeepsTheLastGoodCopy(t *testing.T) {
	tests := []struct {
		failing string
		steps   int
		copies  map[string]string
		want    string
	}{
		{"token", 1, map[string]string{}, "with the root token"},
		{"copy before", 2, map[string]string{}, "the master key is not rotated"},
		{"rotate", 3, map[string]string{copiedName: "before"}, "it may be rotated already, and then "},
		{"copy after", 4, map[string]string{copiedName: "before"}, "opens nothing stored from now on: rerun this command"},
		{"rewrap", 5, map[string]string{copiedName: "after"}, "rerun this command"},
	}
	for _, tt := range tests {
		t.Run(tt.failing, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &rotation{fakeDocker: fakeDocker{config: encryptedProject}, failing: tt.failing}

			_, err := runComposeWith(t, docker.run, strings.NewReader("s.root\n"), io.Discard, "bao", "rotate", dir)

			if err == nil || !strings.Contains(err.Error(), tt.want) || len(docker.steps) != tt.steps {
				t.Fatalf("error = %v after %q, want %d steps and %q", err, docker.steps, tt.steps, tt.want)
			}
			if got := snapshots(t, dir); !reflect.DeepEqual(got, tt.copies) {
				t.Fatalf("copies in the folder = %q, want %q", got, tt.copies)
			}
		})
	}
}

func TestBaoRotateRefusesAnInstallThatUsesAnotherMasterKey(t *testing.T) {
	tests := []struct{ name, config, want string }{
		{"key service outside the project", externalProject, "runs no OpenBao, so it has no master key to rotate"},
		{"another key in the same OpenBao", strings.ReplaceAll(encryptedProject, "/v1/transit", "/v1/team/transit"), "another master key than the one kouadm manages"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &fakeDocker{config: tt.config}

			_, err := runCompose(t, docker, nil, "bao", "rotate", dir)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to hold %q", err, tt.want)
			}
			if want := []dockerCall{composeCall(dir, "", "config", "--format", "json")}; !reflect.DeepEqual(docker.calls, want) {
				t.Fatalf("docker calls = %q, want %q", docker.calls, want)
			}
		})
	}
}
