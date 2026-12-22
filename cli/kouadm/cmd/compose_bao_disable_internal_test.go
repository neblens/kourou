package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	guideKeys = "API_MASTER_KEY_DRIVER=transit\nAPI_MASTER_KEY_URL=http://openbao:8200/v1/team/transit\nAPI_MASTER_KEY_NAME=kourou\nAPI_MASTER_KEY_TOKEN=s.api\n" +
		"export DEVICES_MASTER_KEY_DRIVER=transit\nDEVICES_MASTER_KEY_URL=http://openbao:8200/v1/team/transit\nDEVICES_MASTER_KEY_NAME=kourou\nDEVICES_MASTER_KEY_TOKEN=s.devices\n" +
		"MIGRATE_MASTER_KEY_NAMESPACE=team\n"
	ownSetting     = "# API_MASTER_KEY_DRIVER is set by kouadm\nVAULTWARDEN_MASTER_KEY_SECRET=mine\n"
	stillEncrypted = "  default (0197): builds: 1, uploads in progress: 0, subscriptions: 2\n  other (0198): builds: 0, uploads in progress: 1, subscriptions: 0\n"
)

type shutdown struct {
	*fakeInstall
	counts  []string
	failing string
	steps   []string
}

func (d *shutdown) run(ctx context.Context, env []string, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	line, step, answer := strings.Join(args, " "), "", ""
	switch {
	case slices.Contains(args, "--env-file"):
		preview := *d.fakeInstall
		preview.envFile = args[slices.Index(args, "--env-file")+1]
		return preview.run(ctx, env, name, args, stdin, stdout, stderr)
	case strings.HasSuffix(line, " up -d --wait postgres"):
		step = "start Postgres"
	case slices.Contains(args, encryptedData):
		step = "count"
		if len(d.counts) > 0 {
			answer, d.counts = d.counts[0], d.counts[1:]
		}
	case strings.HasSuffix(line, " stop api"):
		step = "stop"
		if d.failing == "write .env" {
			if err := os.Chmod(d.dir, 0o500); err != nil {
				return err
			}
		}
	case strings.HasSuffix(line, " start api"):
		step = "start again"
	case args[len(args)-1] == "migrate":
		step = "migrate"
	case strings.HasSuffix(line, " up -d"):
		step = "start"
	case strings.HasSuffix(line, " --profile openbao rm -sf bao"):
		step = "remove OpenBao"
	default:
		return d.fakeInstall.run(ctx, env, name, args, stdin, stdout, stderr)
	}
	d.steps = append(d.steps, step)
	if step == d.failing {
		return errors.New("exit status 1")
	}
	_, err := io.WriteString(stdout, answer)
	return err
}

func (d *shutdown) disable(t *testing.T) (out, env string, err error) {
	t.Helper()
	out, err = runComposeWith(t, d.run, strings.NewReader(""), io.Discard, "bao", "disable", d.dir)
	data, readErr := os.ReadFile(filepath.Join(d.dir, envName))
	if readErr != nil {
		t.Fatal(readErr)
	}
	return out, string(data), err
}

func TestBaoDisableWithNothingEncryptedRestartsKourouWithoutAMasterKey(t *testing.T) {
	restarted := []string{"start Postgres", "count", "stop", "count", "migrate", "start"}
	tests := []struct {
		name, env, after string
		services         []string
		steps            []string
		want             string
	}{
		{"the OpenBao kouadm set up", backupReadyEnv + ownSetting, plainEnv + ownSetting, []string{openBaoService}, append(slices.Clone(restarted), "remove OpenBao"), "its volume is kept"},
		{"an OpenBao set up by hand", profiledEnv + guideKeys, profiledEnv, []string{openBaoService, "openbao"}, restarted, "remove the openbao service from your Compose file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &shutdown{fakeInstall: newFakeInstall(t, tt.env)}
			d.services = tt.services

			out, env, err := d.disable(t)

			if err != nil || !slices.Equal(d.steps, tt.steps) {
				t.Fatalf("disable = %v after %q, want %q", err, d.steps, tt.steps)
			}
			if env != tt.after {
				t.Fatalf(".env = %q, want %q", env, tt.after)
			}
			if !strings.Contains(out, tt.want) {
				t.Fatalf("output = %q, want it to hold %q", out, tt.want)
			}
		})
	}
}

func TestBaoDisableRefusesWhileEncryptedDataIsStored(t *testing.T) {
	tests := []struct {
		name          string
		counts, steps []string
	}{
		{"stored before", []string{stillEncrypted}, []string{"start Postgres", "count"}},
		{"stored just before the services API stopped", []string{"", stillEncrypted}, []string{"start Postgres", "count", "stop", "count", "start again"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &shutdown{fakeInstall: newFakeInstall(t, backupReadyEnv), counts: tt.counts}

			_, env, err := d.disable(t)

			if err == nil || !strings.Contains(err.Error(), stillEncrypted) {
				t.Fatalf("error = %v, want what each organization still stores", err)
			}
			if env != backupReadyEnv || !slices.Equal(d.steps, tt.steps) {
				t.Fatalf(".env = %q after %q, want it unchanged after %q", env, d.steps, tt.steps)
			}
		})
	}
}

func TestBaoDisableThatFailsLeavesKourouEncryptingOrSaysHowToFinish(t *testing.T) {
	tests := []struct {
		failing, last, env, want string
	}{
		{"start Postgres", "start Postgres", backupReadyEnv, "start Postgres"},
		{"count", "count", backupReadyEnv, "count what is encrypted"},
		{"stop", "start again", backupReadyEnv, "stop the services API"},
		{"write .env", "start again", backupReadyEnv, "permission denied"},
		{"migrate", "migrate", plainEnv, "run kouadm compose up "},
		{"remove OpenBao", "remove OpenBao", plainEnv, "--profile openbao rm -sf bao"},
	}
	for _, tt := range tests {
		t.Run(tt.failing, func(t *testing.T) {
			d := &shutdown{fakeInstall: newFakeInstall(t, backupReadyEnv), failing: tt.failing}
			t.Cleanup(func() { _ = os.Chmod(d.dir, 0o700) })

			_, env, err := d.disable(t)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to hold %q", err, tt.want)
			}
			if last := d.steps[len(d.steps)-1]; env != tt.env || last != tt.last {
				t.Fatalf(".env = %q after %q, want %q after %q", env, last, tt.env, tt.last)
			}
		})
	}
}

func TestBaoDisableRefusesAnInstallWithoutItsOwnOpenBao(t *testing.T) {
	outside := strings.ReplaceAll(configuredEnv, "http://bao:", "https://bao.example.com:")
	for name, before := range map[string]string{"no encryption": plainEnv, "key service outside the project": outside} {
		t.Run(name, func(t *testing.T) {
			d := &shutdown{fakeInstall: newFakeInstall(t, before)}

			_, env, err := d.disable(t)

			if err == nil || !strings.Contains(err.Error(), "runs no OpenBao of its own, so this command has nothing to turn off") {
				t.Fatalf("error = %v, want a refusal", err)
			}
			if env != before || len(d.steps) != 0 {
				t.Fatalf(".env = %q after %q, want nothing done", env, d.steps)
			}
		})
	}
}

func TestBaoDisableChangesNothingWhileAMasterKeyIsSetOutsideEnv(t *testing.T) {
	for _, variable := range []string{"API_MASTER_KEY_DRIVER", "DEVICES_MASTER_KEY_TOKEN"} {
		t.Run(variable, func(t *testing.T) {
			d := &shutdown{fakeInstall: newFakeInstall(t, backupReadyEnv)}
			d.shell = map[string]string{variable: "set"}
			if variable == "API_MASTER_KEY_DRIVER" {
				d.shell[variable] = "transit"
			}

			_, env, err := d.disable(t)

			if err == nil || !strings.Contains(err.Error(), "gets "+variable+" from outside .env") {
				t.Fatalf("error = %v, want it to name %s", err, variable)
			}
			if env != backupReadyEnv || len(d.steps) != 0 {
				t.Fatalf(".env = %q after %q, want nothing done", env, d.steps)
			}
		})
	}
}
