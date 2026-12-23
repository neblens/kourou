package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	openBaoCopy = "\x1f\x8b\x00\xff copy \r\n\n"
	copiedName  = "kourou-openbao.snap"
	keysVolume  = "kourou_bao"
)

func backUp(t *testing.T, env, config string) string {
	t.Helper()
	f := newFakeInstall(t, env)
	archive, err := runCompose(t, &fakeDocker{config: config}, nil, "backup", "--yes", f.dir, "-")
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func newRestoredHost(t *testing.T) *fakeInstall {
	t.Helper()
	return &fakeInstall{
		dir:      filepath.Join(t.TempDir(), "kourou"),
		services: []string{openBaoService},
		sealed:   true,
		valid:    []string{"s.api", "s.devices", "s.admin", "s.backup"},
		granted:  true,
		kourou:   "absent",
		volumes:  "kourou_metrics\n",
	}
}

func (f *fakeInstall) restore(t *testing.T, o *typist, archive string) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kourou.tar")
	if err := os.WriteFile(path, []byte(archive), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runComposeWith(t, f.run, o, o, "restore", f.dir, path)
	if _, statErr := os.Stat(filepath.Join(f.dir, copiedName)); !os.IsNotExist(statErr) {
		t.Fatalf("copy of OpenBao left in the folder: %v", statErr)
	}
	return out, err
}

func TestComposeBackupOfAnEncryptedInstallHoldsAnExactCopyOfOpenBaoTakenAfterTheDump(t *testing.T) {
	tests := []struct {
		name, storage string
		stops         bool
	}{
		{"local storage", "", true},
		{"a bucket", "STORAGE_DRIVER=s3\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeInstall(t, tt.storage+"BACKUP_MASTER_KEY_TOKEN=s.backup\n")
			docker := &fakeDocker{config: encryptedProject}

			archive, err := runCompose(t, docker, nil, "backup", "--yes", f.dir, "-")
			if err != nil {
				t.Fatal(err)
			}

			want := []dockerCall{
				composeCall(f.dir, "", "run", "--rm", "migrate", "migrate", "roles"),
				composeCall(f.dir, "", "config", "--format", "json"),
				renewCall(f.dir, "s.backup"),
				composeCall(f.dir, "s.backup\n", "exec", "-T", "bao", "sh", "-c", saveOpenBao),
				composeCall(f.dir, "", "stop", "api"),
				composeCall(f.dir, "", "exec", "-T", "postgres", "pg_dump", "-U", "kourou", "-d", "kourou", "-Fc"),
				composeCall(f.dir, "s.backup\n", "exec", "-T", "bao", "sh", "-c", saveOpenBao),
				composeCall(f.dir, "", "start", "api"),
			}
			if !tt.stops {
				want = slices.Concat(want[:4], want[5:7])
			}
			if !reflect.DeepEqual(docker.calls, want) {
				t.Fatalf("docker calls = %q, want %q", docker.calls, want)
			}
			if got := archivedFiles(t, archive)[copiedName]; got != openBaoCopy {
				t.Fatalf("archived copy = %q, want %q", got, openBaoCopy)
			}
		})
	}
}

func TestComposeBackupThatCannotCopyOpenBaoStopsNothingAndLeavesNoArchive(t *testing.T) {
	const token = "BACKUP_MASTER_KEY_TOKEN"
	tests := []struct {
		name, env, failure string
		copyError          error
		want               string
	}{
		{"token never created", "", "", nil, token + " is not set: run kouadm compose bao configure "},
		{"token refused", token + "=s.backup\n", refusedToken, nil, token + " expired or was revoked: to replace it, run kouadm compose bao configure "},
		{"OpenBao locked", token + "=s.backup\n", lockedOpenBao, nil, "run kouadm compose up "},
		{"token without the right to copy", token + "=s.backup\n", "", errors.New("exit status 2"), "copy OpenBao"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeInstall(t, tt.env)
			docker := &fakeDocker{config: encryptedProject, renewFailures: map[string]string{"s.backup": tt.failure}, copyError: tt.copyError}
			archive := filepath.Join(t.TempDir(), "kourou.tar")

			_, err := runCompose(t, docker, nil, "backup", "--yes", f.dir, archive)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to hold %q", err, tt.want)
			}
			if slices.ContainsFunc(docker.calls, func(c dockerCall) bool { return slices.Contains(c.args, "stop") }) {
				t.Fatalf("docker calls = %q, want the services API never stopped", docker.calls)
			}
			if _, err := os.Stat(archive); !os.IsNotExist(err) {
				t.Fatalf("archive left behind: %v", err)
			}
		})
	}
}

func TestComposeRestoreBringsBackOpenBaoAskingOnlyForItsUnsealKey(t *testing.T) {
	tests := []struct{ name, env, config string }{
		{"every process set up", backupReadyEnv, encryptedProject},
		{"set up before the admin process used the master key", olderEnv, setUpBeforeAdminKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, o := newRestoredHost(t), &typist{}

			out, err := f.restore(t, o, backUp(t, tt.env, tt.config))

			if err != nil || f.kourou != "encrypting" || f.loaded != openBaoCopy {
				t.Fatalf("restore = %v, Kourou %s, OpenBao loaded with %q, want Kourou encrypting with %q", err, f.kourou, f.loaded, openBaoCopy)
			}
			if strings.Count(o.screen, lockedNotice) != 1 || strings.Contains(o.screen, "root token") {
				t.Fatalf("screen = %q, want the unseal key asked for once and nothing else", o.screen)
			}
			if !strings.HasSuffix(out, "Compose project "+f.dir+" restored and started.\nNext:\n  kouadm organizations list\n") {
				t.Fatalf("output = %q, want the next steps last", out)
			}
		})
	}
}

func TestComposeRestoreThatCannotFinishWithOpenBaoChangesNothing(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *fakeInstall)
		want   string
	}{
		{"an OpenBao on the host", func(f *fakeInstall) { f.volumes = keysVolume + "\n" }, "already holds an OpenBao, the " + keysVolume + " volume"},
		{"no terminal to paste the unseal key in", func(f *fakeInstall) { f.noTerminal = true }, "run this command from a terminal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoredHost(t)
			tt.change(f)

			_, err := f.restore(t, &typist{}, backUp(t, backupReadyEnv, encryptedProject))

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to hold %q", err, tt.want)
			}
			if _, err := os.Stat(f.dir); !os.IsNotExist(err) {
				t.Fatalf("project written despite the refusal: %v", err)
			}
			changes := func(c string) bool {
				return !strings.Contains(c, " volume ls ") && !strings.Contains(c, " config ") && !strings.HasPrefix(c, "stty ")
			}
			if slices.ContainsFunc(f.commands, changes) {
				t.Fatalf("commands = %q, want nothing changed on the host", f.commands)
			}
		})
	}
}

func TestComposeRestoreOfAnArchiveWithoutACopyUsesTheOpenBaoOfTheHost(t *testing.T) {
	archive := backUp(t, configuredEnv, strings.Replace(encryptedProject, `"API_MASTER_KEY_DRIVER":"transit"`, `"API_MASTER_KEY_DRIVER":""`, 1))
	f := newRestoredHost(t)
	f.volumes, f.initialized, f.noTerminal = keysVolume+"\n", true, true
	f.sealed = false

	if _, err := f.restore(t, &typist{}, archive); err != nil || f.kourou != "encrypting" || f.loaded != "" {
		t.Fatalf("restore = %v, Kourou %s, OpenBao loaded with %q, want Kourou encrypting with the OpenBao of the host", err, f.kourou, f.loaded)
	}
}

func TestComposeRestoreThatCannotStartKourouNamesTheCommandThatFinishes(t *testing.T) {
	tests := []struct {
		name   string
		valid  []string
		typist *typist
		want   []string
	}{
		{"expired tokens", []string{"s.api"}, &typist{}, []string{"restored, but Kourou is not started", "DEVICES_MASTER_KEY_TOKEN expired or was revoked", "BACKUP_MASTER_KEY_TOKEN expired or was revoked"}},
		{"no unseal key", []string{"s.api", "s.devices", "s.admin", "s.backup"}, &typist{gone: "unseal key"}, []string{"restored, but OpenBao is still locked"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoredHost(t)
			f.valid = tt.valid

			_, err := f.restore(t, tt.typist, backUp(t, backupReadyEnv, encryptedProject))

			for _, want := range append(tt.want, "run kouadm compose bao configure "+f.dir) {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want it to hold %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "this command") || f.kourou != "absent" {
				t.Fatalf("error = %v, Kourou %s, want it not started and no advice to restore again", err, f.kourou)
			}
			if _, err := f.configure(t, &typist{}); err != nil || f.kourou != "encrypting" || f.masterKeys != 1 {
				t.Fatalf("configure = %v, Kourou %s with %d master keys, want it to finish the restore", err, f.kourou, f.masterKeys)
			}
		})
	}
}

func TestComposeRestoreThatCannotLoadOpenBaoNeverStartsKourou(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *fakeInstall)
		want   string
	}{
		{"loading fails", func(f *fakeInstall) { f.loadError = errors.New("exit status 2") }, "load the archive's copy of OpenBao"},
		{"an OpenBao already set up in a mounted folder", func(f *fakeInstall) { f.initialized = true }, "already holds keys"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoredHost(t)
			tt.change(f)

			_, err := f.restore(t, &typist{}, backUp(t, backupReadyEnv, encryptedProject))

			if err == nil || !strings.Contains(err.Error(), tt.want) || f.loaded != "" || f.kourou != "absent" {
				t.Fatalf("restore = %v, OpenBao loaded with %q, Kourou %s, want nothing loaded or started and %q", err, f.loaded, f.kourou, tt.want)
			}
		})
	}
}
