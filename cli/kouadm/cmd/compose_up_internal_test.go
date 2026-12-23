package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	plainProject     = `{"services":{"admin":{},"api":{"environment":{"API_MASTER_KEY_DRIVER":"","API_MASTER_KEY_URL":""}},"devices":{},"migrate":{},"postgres":{}}}`
	encryptedProject = `{"services":{"admin":{"environment":{"ADMIN_MASTER_KEY_DRIVER":"transit","ADMIN_MASTER_KEY_URL":"http://bao:8200/v1/transit","ADMIN_MASTER_KEY_NAME":"kourou","ADMIN_MASTER_KEY_TOKEN":"s.admin"}},"api":{"environment":{"API_MASTER_KEY_DRIVER":"transit","API_MASTER_KEY_URL":"http://bao:8200/v1/transit","API_MASTER_KEY_NAME":"kourou","API_MASTER_KEY_TOKEN":"s.api"}},"devices":{"environment":{"DEVICES_MASTER_KEY_DRIVER":"transit","DEVICES_MASTER_KEY_URL":"http://bao:8200/v1/transit","DEVICES_MASTER_KEY_NAME":"kourou","DEVICES_MASTER_KEY_TOKEN":"s.devices"}},"migrate":{},"bao":{"environment":null},"postgres":{}}}`
	externalProject  = `{"services":{"admin":{},"api":{"environment":{"API_MASTER_KEY_DRIVER":"transit","API_MASTER_KEY_URL":"https://bao.example.com/v1/transit","API_MASTER_KEY_NAME":"kourou"}},"devices":{},"migrate":{},"postgres":{}}}`
	pendingGrants    = "kourou-admin stopped: key service grants are pending: rerun with MIGRATE_MASTER_KEY_TOKEN set to an admin token\n"
)

var (
	otherOpenBaoProject = strings.NewReplacer("http://bao:", "http://openbao:", `"bao":{`, `"openbao":{`).Replace(encryptedProject)
	setUpBeforeAdminKey = strings.NewReplacer(
		`"ADMIN_MASTER_KEY_DRIVER":"transit"`, `"ADMIN_MASTER_KEY_DRIVER":""`,
		`"ADMIN_MASTER_KEY_URL":"http://bao:8200/v1/transit"`, `"ADMIN_MASTER_KEY_URL":""`,
		`"ADMIN_MASTER_KEY_NAME":"kourou"`, `"ADMIN_MASTER_KEY_NAME":""`,
		`"ADMIN_MASTER_KEY_TOKEN":"s.admin"`, `"ADMIN_MASTER_KEY_TOKEN":""`,
	).Replace(encryptedProject)
)

func (d *fakeDocker) answer(url string, stdout io.Writer) error {
	if d.silent != "" && strings.Contains(url, d.silent) {
		return errors.New("exit status 143")
	}
	if strings.HasSuffix(url, "/v1/sys/seal-status") {
		_, err := fmt.Fprintf(stdout, `{"type":"shamir","initialized":true,"sealed":%t}`, d.sealed)
		return err
	}
	return nil
}

func answerCall(dir, url string) dockerCall {
	return composeCall(dir, "", "exec", "-T", "postgres", "timeout", "120", "sh", "-c", untilAnswers, url)
}

func TestComposeUpStartsTheInstallAndAsksOnlyForTheKeyOfALockedOpenBao(t *testing.T) {
	dir, _ := newBackupProject(t)
	config := composeCall(dir, "", "config", "--format", "json")
	startBao := composeCall(dir, "", "up", "-d", "postgres", "bao")
	state := answerCall(dir, "http://bao:8200/v1/sys/seal-status")
	unseal := composeCall(dir, "unseal-key\n", "exec", "bao", "bao", "operator", "unseal")
	active := answerCall(dir, "http://bao:8200/v1/sys/health")
	start := []dockerCall{
		composeCall(dir, "", "run", "--rm", "migrate"),
		composeCall(dir, "", "up", "-d"),
		answerCall(dir, "http://api:3100/healthz"),
		answerCall(dir, "http://devices:3101/healthz"),
	}
	tests := []struct {
		name   string
		docker *fakeDocker
		before []dockerCall
	}{
		{"no encryption", &fakeDocker{config: plainProject}, []dockerCall{config}},
		{"another OpenBao in the project", &fakeDocker{config: otherOpenBaoProject, sealed: true}, []dockerCall{config}},
		{"OpenBao unlocked", &fakeDocker{config: encryptedProject}, []dockerCall{config, startBao, state, active}},
		{"OpenBao locked", &fakeDocker{config: encryptedProject, sealed: true}, []dockerCall{config, startBao, state, unseal, state, active}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runCompose(t, tt.docker, strings.NewReader("unseal-key\n"), "up", dir)

			if want := slices.Concat(tt.before, start); err != nil || !reflect.DeepEqual(tt.docker.calls, want) {
				t.Fatalf("up = %v, docker calls = %q, want %q", err, tt.docker.calls, want)
			}
			if want := "Compose project " + dir + " started: the services API and the devices API answer.\n"; out != want {
				t.Fatalf("output = %q, want %q", out, want)
			}
		})
	}
}

func TestComposeUpGivesAMigrationNeedingNewRightsAShortLivedTokenAndKeepsTheRootTokenOutOfEveryArgument(t *testing.T) {
	const policy = `path "sys/policies/acl/kourou-api" { capabilities = ["create", "read", "update"] }
path "sys/policies/acl/kourou-devices" { capabilities = ["create", "read", "update"] }
path "sys/policies/acl/kourou-rewrap" { capabilities = ["create", "read", "update"] }
path "sys/policies/acl/kourou-admin" { capabilities = ["create", "read", "update"] }
path "transit/keys/kourou" { capabilities = ["read"] }
path "transit/encrypt/kourou" { capabilities = ["update"] }
`
	tests := []struct{ name, config string }{
		{"every process set up", encryptedProject},
		{"set up before the admin process used the master key", setUpBeforeAdminKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &fakeDocker{config: tt.config, pending: pendingGrants}

			if _, err := runCompose(t, docker, strings.NewReader("s.root\n"), "up", dir); err != nil {
				t.Fatal(err)
			}

			if want := []string{"MIGRATE_MASTER_KEY_TOKEN=s.minted"}; !slices.Equal(docker.tokens, want) {
				t.Fatalf("migration environment = %q, want %q", docker.tokens, want)
			}
			mint := slices.IndexFunc(docker.calls, func(c dockerCall) bool { return slices.Contains(c.args, createMigrateToken) })
			if want := "s.root\n" + policy; mint < 0 || docker.calls[mint].stdin != want {
				t.Fatalf("docker calls = %q, want one minting a token with input %q", docker.calls, want)
			}
			for _, call := range docker.calls {
				if args := strings.Join(call.args, " "); strings.Contains(args, "s.root") || strings.Contains(args, "s.minted") {
					t.Fatalf("%s %s holds a token", call.name, args)
				}
			}
		})
	}
}

func TestComposeUpNeverAsksForTheRootTokenOfAMasterKeyItDoesNotManage(t *testing.T) {
	tests := []struct{ name, config, want string }{
		{"key service outside the project", externalProject, "apply the migrations"},
		{"another key in the same OpenBao", strings.ReplaceAll(encryptedProject, "/v1/transit", "/v1/team/transit"), "another master key than the one kouadm manages: follow the guide"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &fakeDocker{config: tt.config, pending: pendingGrants}

			_, err := runCompose(t, docker, strings.NewReader("s.root\n"), "up", dir)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to hold %q", err, tt.want)
			}
			if last := docker.calls[len(docker.calls)-1]; !reflect.DeepEqual(last, composeCall(dir, "", "run", "--rm", "migrate")) {
				t.Fatalf("last docker call = %q, want nothing after the migrations", last)
			}
		})
	}
}

func TestComposeUpWithAnEmptyOpenBaoStartsNothingAndNamesTheCommandThatSetsItUp(t *testing.T) {
	f := newFakeInstall(t, configuredEnv)

	_, err := runComposeWith(t, f.run, &typist{}, &typist{}, "up", f.dir)

	if want := "OpenBao is not initialized: run kouadm compose bao configure " + f.dir; err == nil || err.Error() != want || f.kourou != "plain" {
		t.Fatalf("up = %v, Kourou %s, want %q and nothing started", err, f.kourou, want)
	}
}

func TestComposeUpFailsNamingTheAPIThatDoesNotAnswer(t *testing.T) {
	for _, service := range []string{"api", "devices"} {
		t.Run(service, func(t *testing.T) {
			dir, _ := newBackupProject(t)

			_, err := runCompose(t, &fakeDocker{config: plainProject, silent: "//" + service + ":"}, nil, "up", dir)

			if want := "docker compose logs " + service; err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want it to name %q", err, want)
			}
		})
	}
}

func TestInterruptingTheRootTokenPromptShowsTypingAgain(t *testing.T) {
	stdin, _, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	var modes []string
	stty := func(ctx context.Context, _ []string, _ string, args []string, _ io.Reader, _, _ io.Writer) error {
		defer cancel()
		modes = append(modes, args...)
		if _, err := stdin.Stat(); err != nil {
			return err
		}
		return ctx.Err()
	}

	_, err = session{stdin: stdin, stderr: io.Discard, run: stty}.readHidden(ctx, "token: ")

	if want := []string{"-echo", "echo"}; !slices.Equal(modes, want) || err == nil || err.Error() != context.Canceled.Error() {
		t.Fatalf("stty modes = %q, error = %v, want %q and only the cancellation", modes, err, want)
	}
}

func TestComposeDownStopsEverythingButOpenBao(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   []string
		kept   string
	}{
		{"no encryption", plainProject, []string{"down"}, ""},
		{"OpenBao in the project", encryptedProject, []string{"down", "admin", "api", "devices", "migrate", "postgres"}, "OpenBao keeps running, so the next kouadm compose up asks for no key unless it restarts.\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &fakeDocker{config: tt.config}

			out, err := runCompose(t, docker, nil, "down", dir)

			if want := composeCall(dir, "", tt.want...); err != nil || !reflect.DeepEqual(docker.calls[len(docker.calls)-1], want) {
				t.Fatalf("down = %v, docker calls = %q, want %q last", err, docker.calls, want)
			}
			if want := "Compose project " + dir + " stopped, its data kept.\n" + tt.kept; out != want {
				t.Fatalf("output = %q, want %q", out, want)
			}
		})
	}
}
