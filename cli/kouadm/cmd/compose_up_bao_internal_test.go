package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	plainEnv      = "KOUROU_VERSION=v1.2.0\n# kept\nCOMPOSE_PROFILES=metrics\nPOSTGRES_PASSWORD=x\n"
	profiledEnv   = "KOUROU_VERSION=v1.2.0\n# kept\nCOMPOSE_PROFILES=metrics,openbao\nPOSTGRES_PASSWORD=x\n"
	configuredEnv = profiledEnv + "API_MASTER_KEY_DRIVER=transit\nAPI_MASTER_KEY_URL=http://bao:8200/v1/transit\nAPI_MASTER_KEY_NAME=kourou\nAPI_MASTER_KEY_TOKEN=s.api\n" +
		"DEVICES_MASTER_KEY_DRIVER=transit\nDEVICES_MASTER_KEY_URL=http://bao:8200/v1/transit\nDEVICES_MASTER_KEY_NAME=kourou\nDEVICES_MASTER_KEY_TOKEN=s.devices\n"
	adminReadyEnv  = configuredEnv + adminSettings + "ADMIN_MASTER_KEY_TOKEN=s.admin\n"
	backupReadyEnv = adminReadyEnv + "BACKUP_MASTER_KEY_TOKEN=s.backup\n"
	adminSettings  = "ADMIN_MASTER_KEY_DRIVER=transit\nADMIN_MASTER_KEY_URL=http://bao:8200/v1/transit\nADMIN_MASTER_KEY_NAME=kourou\n"
)

type fakeInstall struct {
	dir                 string
	services            []string
	noTerminal          bool
	databaseDown        bool
	shell               map[string]string
	initialized, sealed bool
	inits, masterKeys   int
	valid               []string
	granted             bool
	kourou              string
	dieAfter            string
	commands            []string
	backupPolicy        string
	volumes             string
	loaded              string
	loadError           error
	postgres            bool
}

func newFakeInstall(t *testing.T, env string) *fakeInstall {
	t.Helper()
	dir, _ := newBackupProject(t)
	if err := os.WriteFile(filepath.Join(dir, envName), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	return &fakeInstall{dir: dir, services: []string{openBaoService}, sealed: true, kourou: "plain"}
}

func (f *fakeInstall) env(name string) string {
	env, _ := os.ReadFile(filepath.Join(f.dir, envName))
	return envValue(env, name)
}

func (f *fakeInstall) resolved(name string) string {
	if value, ok := f.shell[name]; ok {
		return value
	}
	return f.env(name)
}

func (f *fakeInstall) run(ctx context.Context, env []string, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	line := strings.Join(append([]string{name}, args...), " ")
	f.commands = append(f.commands, line)
	var input string
	if stdin != nil && name != "stty" {
		buffer := make([]byte, 4096)
		n, _ := stdin.Read(buffer)
		input = string(buffer[:n])
	}
	token, _, _ := strings.Cut(input, "\n")
	step, err := "", error(nil)
	switch {
	case name == "stty":
		if _, file := stdin.(*os.File); file || f.noTerminal {
			return errors.New("not a tty")
		}
	case slices.Contains(args, "config"):
		return f.config(stdout, args)
	case strings.HasSuffix(line, " up -d --wait postgres"):
		f.postgres = true
	case slices.Contains(args, "psql"):
		if f.databaseDown || !f.postgres {
			return errors.New("exit status 2")
		}
		if slices.Contains(args, forgetGrants) {
			f.granted = false
		}
		answer := "f\n"
		if f.granted {
			answer = "t\n"
		}
		_, err = io.WriteString(stdout, answer)
	case strings.HasSuffix(line, "/v1/sys/seal-status"):
		_, err = fmt.Fprintf(stdout, `{"initialized":%t,"sealed":%t}`, f.initialized, f.sealed)
	case strings.HasSuffix(line, " up -d --wait postgres bao"):
		step = "start OpenBao"
		f.postgres = true
	case slices.Contains(args, "init"):
		step = "initialize"
		f.initialized = true
		f.inits++
		_, err = io.WriteString(stdout, "Unseal Key 1: unseal-key\n\nInitial Root Token: s.root\n")
	case slices.Contains(args, "unseal"):
		step = "unlock"
		if token != "unseal-key" {
			return errors.New("exit status 2")
		}
		f.sealed = false
	case slices.Contains(args, renewToken):
		if !slices.Contains(f.valid, token) {
			_, _ = io.WriteString(stderr, refusedToken)
			return errors.New("exit status 2")
		}
		_, err = io.WriteString(stdout, `{"auth":{"lease_duration":2764800}}`)
	case slices.Contains(args, createMasterKey):
		step = "create the master key"
		if err = f.root(token); err == nil && f.masterKeys == 0 {
			f.masterKeys++
		}
	case slices.Contains(args, findMasterKey):
		if err = f.root(token); err == nil && f.masterKeys == 0 {
			return errors.New("exit status 2")
		}
	case slices.Contains(args, "volume"):
		_, err = io.WriteString(stdout, f.volumes)
	case slices.Contains(args, loadOpenBao):
		if f.loadError != nil {
			return f.loadError
		}
		f.loaded, f.initialized, f.sealed = input, true, false
		f.masterKeys++
	case strings.HasSuffix(line, " restart bao"):
		f.sealed = true
	case slices.Contains(args, createToken), slices.Contains(args, createBackupToken), slices.Contains(args, createMigrateToken):
		policy := args[len(args)-1]
		if policy == "kourou-backup" {
			_, f.backupPolicy, _ = strings.Cut(input, "\n")
		}
		step = "create the token of " + policy
		if err = f.root(token); err == nil {
			created := fmt.Sprintf("s.%s-%d", policy, len(f.valid))
			f.valid = append(f.valid, created)
			_, err = io.WriteString(stdout, created+"\n")
		}
	case strings.HasSuffix(line, " stop api devices admin"):
		step = "stop Kourou"
		f.kourou = "stopped"
	case args[len(args)-1] == "migrate":
		step = "migrate"
		if f.env("API_MASTER_KEY_DRIVER") != "" && len(env) == 0 && !f.granted {
			_, _ = io.WriteString(stderr, pendingGrants)
			return errors.New("exit status 1")
		}
		f.granted = f.granted || len(env) > 0
	case strings.HasSuffix(line, " up -d"):
		step = "start Kourou"
		f.kourou = "plain"
		if f.env("API_MASTER_KEY_DRIVER") == "transit" && slices.Contains(f.valid, f.env("API_MASTER_KEY_TOKEN")) && slices.Contains(f.valid, f.env("DEVICES_MASTER_KEY_TOKEN")) {
			f.kourou = "encrypting"
		}
	}
	if err == nil && step != "" && step == f.dieAfter {
		return errors.New("signal: killed")
	}
	return err
}

func (f *fakeInstall) root(token string) error {
	if token != "s.root" {
		return errors.New("exit status 2")
	}
	return nil
}

func (f *fakeInstall) config(stdout io.Writer, args []string) error {
	var profiles []string
	for i, arg := range args {
		if arg == "--profile" {
			profiles = append(profiles, args[i+1])
		}
	}
	if profiles == nil {
		profiles = strings.Split(f.resolved("COMPOSE_PROFILES"), ",")
	}
	type service struct {
		Environment map[string]string `json:"environment"`
	}
	services := map[string]service{"admin": {}, "migrate": {}, "postgres": {}}
	for name, prefix := range map[string]string{"api": "API", "devices": "DEVICES", "admin": "ADMIN"} {
		services[name] = service{Environment: map[string]string{}}
		for _, setting := range []string{"DRIVER", "URL", "NAME", "TOKEN"} {
			variable := prefix + "_MASTER_KEY_" + setting
			services[name].Environment[variable] = f.resolved(variable)
		}
	}
	for _, name := range f.services {
		if name != openBaoService || slices.Contains(profiles, openBaoProfile) {
			services[name] = service{}
		}
	}
	return json.NewEncoder(stdout).Encode(map[string]any{"services": services})
}

type typist struct {
	screen string
	gone   string
}

func (o *typist) Write(p []byte) (int, error) {
	o.screen += string(p)
	return len(p), nil
}

func (o *typist) Read(p []byte) (int, error) {
	answer, asked := "unseal-key", "unseal key"
	if strings.LastIndex(o.screen, "root token,") > strings.LastIndex(o.screen, "paste its unseal key") {
		answer, asked = "s.root", "root token"
	}
	if asked == o.gone {
		return 0, io.EOF
	}
	return copy(p, answer+"\n"), nil
}

func (f *fakeInstall) up(t *testing.T, o *typist) (string, error) {
	t.Helper()
	out, err := runComposeWith(t, f.run, o, o, "up", f.dir)
	if asked := strings.Count(o.screen, "OpenBao root token, nothing shows"); asked > 1 {
		t.Fatalf("screen = %q, want the root token asked for at most once per run", o.screen)
	}
	env, readErr := os.ReadFile(filepath.Join(f.dir, envName))
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, secret := range []string{"unseal-key", "s.root"} {
		if strings.Contains(strings.Join(f.commands, "\n")+out+string(env), secret) {
			t.Fatalf("%s reached a command argument, the output or .env", secret)
		}
	}
	return out, err
}

func TestComposeUpSettingOpenBaoUpInterruptedAnywhereFinishesOnRerunWithOneMasterKeyAndNeverRunsUnencryptedAfterTheSwitch(t *testing.T) {
	tests := []struct{ dieAfter, kourou string }{
		{"", "encrypting"},
		{"start OpenBao", "plain"},
		{"initialize", "plain"},
		{"unlock", "plain"},
		{"create the master key", "plain"},
		{"create the token of kourou-api", "plain"},
		{"create the token of kourou-devices", "plain"},
		{"create the token of kourou-admin", "plain"},
		{"create the token of kourou-backup", "plain"},
		{"stop Kourou", "stopped"},
		{"create the token of kourou-migrate", "stopped"},
		{"migrate", "stopped"},
		{"start Kourou", "encrypting"},
	}
	for _, tt := range tests {
		t.Run("after "+tt.dieAfter, func(t *testing.T) {
			f := newFakeInstall(t, plainEnv)
			f.dieAfter = tt.dieAfter

			o := &typist{}
			_, err := f.up(t, o)
			if (err != nil) != (tt.dieAfter != "") || f.kourou != tt.kourou {
				t.Fatalf("first run = %v, Kourou %s, want it %s", err, f.kourou, tt.kourou)
			}
			if strings.Contains(o.screen, pendingGrants) {
				t.Fatalf("screen = %q, want no refused migration when the root token is known", o.screen)
			}
			f.dieAfter, f.postgres = "", false
			if _, err := f.up(t, &typist{}); err != nil {
				t.Fatal(err)
			}

			if f.inits != 1 || f.masterKeys != 1 || f.kourou != "encrypting" {
				t.Fatalf("OpenBao initialized %d times with %d master keys, Kourou %s, want one of each and Kourou encrypting", f.inits, f.masterKeys, f.kourou)
			}
			if env, _ := os.ReadFile(filepath.Join(f.dir, envName)); !strings.Contains(string(env), adminSettings) || !slices.Contains(f.valid, f.env("ADMIN_MASTER_KEY_TOKEN")) {
				t.Fatalf(".env = %q, want the admin process given the master key and a token of its own", env)
			}
			if got := f.env("COMPOSE_PROFILES"); got != "metrics,openbao" {
				t.Fatalf("COMPOSE_PROFILES = %q, want the operator's profile kept", got)
			}
		})
	}
}

func TestComposeUpCreatesNoMasterKeyUntilBothSecretsArePastedBack(t *testing.T) {
	for _, secret := range []string{"unseal key", "root token"} {
		t.Run(secret, func(t *testing.T) {
			f := newFakeInstall(t, plainEnv)

			_, err := f.up(t, &typist{gone: secret})

			if err == nil || f.masterKeys != 0 || f.kourou != "plain" || f.env("API_MASTER_KEY_DRIVER") != "" {
				t.Fatalf("up = %v, %d master keys, Kourou %s, want a failure that changes nothing in Kourou", err, f.masterKeys, f.kourou)
			}
		})
	}
}

func TestComposeUpAddsOnlyWhatIsMissingOrRefusedAndNeedsNoTerminalOtherwise(t *testing.T) {
	const copyOnly = `path "sys/storage/raft/snapshot" { capabilities = ["read"] }` + "\n"
	tests := []struct {
		name, env    string
		valid        []string
		want, policy string
	}{
		{"all valid", backupReadyEnv, []string{"s.api", "s.devices", "s.admin", "s.backup"}, backupReadyEnv, ""},
		{"one refused", backupReadyEnv, []string{"s.api", "s.admin", "s.backup"}, strings.Replace(backupReadyEnv, "s.devices", "s.kourou-devices-3", 1), ""},
		{"one missing", adminReadyEnv, []string{"s.api", "s.devices", "s.admin"}, strings.Replace(backupReadyEnv, "s.backup", "s.kourou-backup-3", 1), copyOnly},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeInstall(t, tt.env)
			f.initialized, f.sealed, f.masterKeys, f.valid, f.granted = true, false, 1, tt.valid, true
			f.noTerminal = tt.want == tt.env
			o := &typist{}

			if _, err := f.up(t, o); err != nil {
				t.Fatal(err)
			}

			path := filepath.Join(f.dir, envName)
			got, _ := os.ReadFile(path)
			if info, err := os.Stat(path); err != nil || string(got) != tt.want || info.Mode().Perm() != 0o600 {
				t.Fatalf(".env = %q, %v, want %q with its mode kept", got, err, tt.want)
			}
			if asked := strings.Contains(o.screen, "root token"); asked != (tt.want != tt.env) {
				t.Fatalf("screen = %q, want the root token asked for only to create a token", o.screen)
			}
			if strings.Contains(strings.Join(f.commands, "\n"), createMasterKey) {
				t.Fatalf("commands = %q, want no master key created", f.commands)
			}
			if rewritten := strings.Contains(strings.Join(f.commands, "\n"), createMigrateToken); rewritten != (tt.want != tt.env) {
				t.Fatalf("policies written again = %v, want it with each new token, since an older copy of OpenBao may lack them", rewritten)
			}
			if f.backupPolicy != tt.policy {
				t.Fatalf("policy of the backup token = %q, want %q", f.backupPolicy, tt.policy)
			}
		})
	}
}

func TestComposeUpStartsKourouWithoutTheRootTokenWhenOnlyTheBackupTokenIsRefused(t *testing.T) {
	f, o := newFakeInstall(t, backupReadyEnv), &typist{gone: "root token"}
	f.initialized, f.sealed, f.masterKeys, f.valid, f.granted, f.kourou = true, false, 1, []string{"s.api", "s.devices", "s.admin"}, true, "stopped"

	_, err := f.up(t, o)

	if err != nil || f.kourou != "encrypting" || !strings.Contains(o.screen, "BACKUP_MASTER_KEY_TOKEN is not replaced") {
		t.Fatalf("up = %v, Kourou %s, screen %q, want it started and the backup token named", err, f.kourou, o.screen)
	}
	if env, _ := os.ReadFile(filepath.Join(f.dir, envName)); string(env) != backupReadyEnv {
		t.Fatalf(".env = %q, want it unchanged", env)
	}
}

func TestComposeUpRefusesWhatItCannotSafelySetUp(t *testing.T) {
	const externalEnv = plainEnv + "API_MASTER_KEY_DRIVER=transit\nAPI_MASTER_KEY_URL=https://vault.example.com/v1/transit\nAPI_MASTER_KEY_NAME=kourou\nAPI_MASTER_KEY_TOKEN=\n" +
		"DEVICES_MASTER_KEY_DRIVER=transit\nDEVICES_MASTER_KEY_URL=\nDEVICES_MASTER_KEY_NAME=kourou\nDEVICES_MASTER_KEY_TOKEN=s.devices\n"
	tests := []struct {
		name, env string
		change    func(f *fakeInstall)
		want      string
	}{
		{"no terminal", plainEnv, func(f *fakeInstall) { f.noTerminal = true }, "run this command from a terminal"},
		{"an external key service with empty variables", externalEnv, func(*fakeInstall) {}, "API_MASTER_KEY_TOKEN, DEVICES_MASTER_KEY_URL, ADMIN_MASTER_KEY_DRIVER, ADMIN_MASTER_KEY_URL, ADMIN_MASTER_KEY_NAME, ADMIN_MASTER_KEY_TOKEN empty"},
		{"a lost OpenBao volume", backupReadyEnv, func(*fakeInstall) {}, "its volume was lost"},
		{"another OpenBao than the one that encrypted", backupReadyEnv, func(f *fakeInstall) { f.initialized = true }, "not the one that encrypted your builds"},
		{"a lost OpenBao volume with its tokens deleted from .env", profiledEnv, func(f *fakeInstall) { f.granted = true }, "its volume was lost"},
		{"a database that does not answer", plainEnv, func(f *fakeInstall) { f.databaseDown = true }, "find whether the database already uses a master key"},
		{"a shell that turns OpenBao off", profiledEnv, func(f *fakeInstall) { f.shell = map[string]string{"COMPOSE_PROFILES": "metrics"} }, "remove COMPOSE_PROFILES from your shell"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeInstall(t, tt.env)
			tt.change(f)

			_, err := f.up(t, &typist{})

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to hold %q", err, tt.want)
			}
			got, _ := os.ReadFile(filepath.Join(f.dir, envName))
			if string(got) != tt.env || f.inits+f.masterKeys != 0 || f.kourou != "plain" {
				t.Fatalf(".env = %q, %d initializations, %d master keys, Kourou %s, want nothing changed", got, f.inits, f.masterKeys, f.kourou)
			}
		})
	}
}

func TestComposeUpStartsAnInstallFromAReleaseWithoutOpenBaoAsItIsAndSuggestsAnUpdate(t *testing.T) {
	f, o := newFakeInstall(t, plainEnv), &typist{}
	f.services, f.noTerminal, f.kourou = nil, true, "stopped"

	_, err := f.up(t, o)

	if err != nil || f.kourou != "plain" || f.inits != 0 || !strings.Contains(o.screen, "run kouadm compose update "+f.dir) {
		t.Fatalf("up = %v, Kourou %s, screen %q, want it started with an update suggested", err, f.kourou, o.screen)
	}
	if env, _ := os.ReadFile(filepath.Join(f.dir, envName)); string(env) != plainEnv {
		t.Fatalf(".env = %q, want %q", env, plainEnv)
	}
}

func TestComposeUpNeverPrintsTheKeysIntoAFile(t *testing.T) {
	for _, path := range []string{filepath.Join(t.TempDir(), "log"), os.DevNull} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			f := newFakeInstall(t, plainEnv)
			file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })

			_, err = runComposeWith(t, f.run, &typist{}, file, "up", f.dir)

			if err == nil || f.inits != 0 {
				t.Fatalf("up = %v, %d initializations, want a refusal before any", err, f.inits)
			}
		})
	}
}

func TestComposeUpNeverStartsKourouWithASettingThatOverridesTheMasterKeyItSetUp(t *testing.T) {
	for name, value := range map[string]string{"DEVICES_MASTER_KEY_NAME": "other", "ADMIN_MASTER_KEY_DRIVER": ""} {
		t.Run(name, func(t *testing.T) {
			f := newFakeInstall(t, plainEnv)
			f.shell = map[string]string{name: value}

			_, err := f.up(t, &typist{})

			if err == nil || !strings.Contains(err.Error(), "remove the MASTER_KEY variables") || f.kourou != "stopped" {
				t.Fatalf("up = %v, Kourou %s, want it kept stopped", err, f.kourou)
			}
		})
	}
}

func TestUpDownAndRenewRefuseAShellThatHidesOpenBao(t *testing.T) {
	for _, command := range [][]string{{"up"}, {"down"}, {"bao", "renew"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			f := newFakeInstall(t, configuredEnv)
			f.shell = map[string]string{"COMPOSE_PROFILES": ""}

			_, err := runComposeWith(t, f.run, &typist{}, &typist{}, append(command, f.dir)...)

			if err == nil || !strings.Contains(err.Error(), "remove COMPOSE_PROFILES from your shell") || f.kourou != "plain" {
				t.Fatalf("%v = %v, Kourou %s, want a refusal that changes nothing", command, err, f.kourou)
			}
		})
	}
}
