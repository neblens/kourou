package cmd

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestComposeRestartRecreatesOnlyKourou(t *testing.T) {
	dir := newFakeInstall(t, backupReadyEnv).dir
	config := composeCall(dir, "", "config", "--format", "json")
	prepared := []dockerCall{
		composeCall(dir, "", "up", "-d", "--wait", "postgres", "bao"),
		answerCall(dir, "http://bao:8200/v1/sys/seal-status"),
		answerCall(dir, "http://bao:8200/v1/sys/health"),
		renewCall(dir, "s.api"), renewCall(dir, "s.devices"), renewCall(dir, "s.admin"), renewCall(dir, "s.backup"),
	}
	restarted := []dockerCall{
		composeCall(dir, "", "run", "--rm", "migrate"),
		composeCall(dir, "", "up", "-d", "--force-recreate", "api", "devices", "admin"),
		answerCall(dir, "http://api:3100/healthz"),
		answerCall(dir, "http://devices:3101/healthz"),
	}
	tests := []struct {
		name, config string
		before       []dockerCall
	}{
		{"OpenBao shipped with the install", encryptedProject, prepared},
		{"the operator's own OpenBao in the project", otherOpenBaoProject, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docker, screen := &fakeDocker{config: tt.config}, &strings.Builder{}

			_, err := runComposeWith(t, docker.run, nil, screen, "restart", dir)

			if want := slices.Concat([]dockerCall{config}, tt.before, restarted); err != nil || !reflect.DeepEqual(docker.calls, want) {
				t.Fatalf("restart = %v, docker calls = %q, want %q", err, docker.calls, want)
			}
			if !strings.Contains(screen.String(), "transfers in progress are cut, and clients resume them") {
				t.Fatalf("screen = %q, want it to say what a restart cuts", screen)
			}
		})
	}
}

func TestComposeRestartThatCouldNotStartAgainLeavesKourouRunning(t *testing.T) {
	tests := []struct {
		name, env string
		granted   bool
		typist    *typist
		want      string
	}{
		{"no key service", plainEnv, true, &typist{}, "run kouadm compose up "},
		{"OpenBao locked and no unseal key", backupReadyEnv, true, &typist{gone: "unseal key"}, "unlock OpenBao"},
		{"a release that needs new rights and no root token", backupReadyEnv, false, &typist{gone: "root token"}, "read the root token"},
		{"a token refused and no root token", strings.Replace(backupReadyEnv, "s.devices", "s.revoked", 1), true, &typist{gone: "root token"}, "read the root token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeInstall(t, tt.env)
			f.initialized, f.masterKeys, f.granted, f.valid = true, 1, tt.granted, []string{"s.api", "s.devices", "s.admin", "s.backup"}

			_, err := runComposeWith(t, f.run, tt.typist, tt.typist, "restart", f.dir)

			if err == nil || !strings.Contains(err.Error(), tt.want) || f.kourou != "plain" {
				t.Fatalf("restart = %v, Kourou %s, want an error holding %q and Kourou left running", err, f.kourou, tt.want)
			}
		})
	}
}
