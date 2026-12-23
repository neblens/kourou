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
	plainProject     = `{"services":{"admin":{},"api":{},"devices":{},"migrate":{},"postgres":{}}}`
	encryptedProject = `{"services":{"admin":{"environment":{"ADMIN_MASTER_KEY_URL":"http://bao:8200/v1/transit","ADMIN_MASTER_KEY_NAME":"kourou","ADMIN_MASTER_KEY_TOKEN":"s.admin"}},"api":{"environment":{"API_MASTER_KEY_URL":"http://bao:8200/v1/transit","API_MASTER_KEY_NAME":"kourou","API_MASTER_KEY_TOKEN":"s.api"}},"devices":{"environment":{"DEVICES_MASTER_KEY_URL":"http://bao:8200/v1/transit","DEVICES_MASTER_KEY_NAME":"kourou","DEVICES_MASTER_KEY_TOKEN":"s.devices"}},"migrate":{},"bao":{"environment":null},"postgres":{}}}`
	pendingGrants    = "kourou-admin stopped: key service grants are pending: rerun with MIGRATE_MASTER_KEY_TOKEN set to an admin token\n"
)

var externalProject = strings.ReplaceAll(encryptedProject, "http://bao:8200", "https://bao.example.com")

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

func ownCall(dir string) dockerCall {
	return composeCall(dir, "", "run", "--rm", "--no-deps", "--user", "root", "--entrypoint", "find", "--volume", dir+"/secrets:/secrets", "--volume", dir+"/storage:/storage", "postgres", "/secrets", "/storage", "-depth", "-exec", "chown", "-h", "65532:65532", "{}", "+")
}

func TestComposeUpStartsTheInstallAndAsksOnlyForTheKeyOfALockedOpenBao(t *testing.T) {
	dir := newFakeInstall(t, backupReadyEnv).dir
	config := composeCall(dir, "", "config", "--format", "json")
	startBao := composeCall(dir, "", "up", "-d", "--wait", "postgres", "bao")
	state := answerCall(dir, "http://bao:8200/v1/sys/seal-status")
	unseal := composeCall(dir, "unseal-key\n", "exec", "bao", "bao", "operator", "unseal")
	active := answerCall(dir, "http://bao:8200/v1/sys/health")
	renewed := []dockerCall{renewCall(dir, "s.api"), renewCall(dir, "s.devices"), renewCall(dir, "s.admin"), renewCall(dir, "s.backup")}
	started := func(flags ...string) []dockerCall {
		return []dockerCall{
			ownCall(dir),
			composeCall(dir, "", "run", "--rm", "migrate"),
			composeCall(dir, "", append([]string{"up", "-d"}, flags...)...),
			answerCall(dir, "http://api:3100/healthz"),
			answerCall(dir, "http://devices:3101/healthz"),
		}
	}
	tests := []struct {
		name   string
		docker *fakeDocker
		want   []dockerCall
	}{
		{"key service outside the project", &fakeDocker{config: externalProject, sealed: true}, slices.Concat([]dockerCall{config}, started("--scale", "bao=0"))},
		{"services running as another user", &fakeDocker{config: strings.Replace(externalProject, `"api":{`, `"api":{"user":"1000:1000",`, 1)}, slices.Concat([]dockerCall{config}, started("--scale", "bao=0")[1:])},
		{"OpenBao unlocked", &fakeDocker{config: encryptedProject}, slices.Concat([]dockerCall{config, startBao, state, active}, renewed, started())},
		{"OpenBao locked", &fakeDocker{config: encryptedProject, sealed: true}, slices.Concat([]dockerCall{config, startBao, state, unseal, state, active}, renewed, started())},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runCompose(t, tt.docker, strings.NewReader("unseal-key\n"), "up", dir)

			if err != nil || !reflect.DeepEqual(tt.docker.calls, tt.want) {
				t.Fatalf("up = %v, docker calls = %q, want %q", err, tt.docker.calls, tt.want)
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
	dir := newFakeInstall(t, backupReadyEnv).dir
	docker := &fakeDocker{config: encryptedProject, pending: pendingGrants}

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
}

func TestComposeUpNeverAsksForTheRootTokenOfAKeyServiceOutsideTheProject(t *testing.T) {
	dir, _ := newBackupProject(t)
	docker := &fakeDocker{config: externalProject, pending: pendingGrants}

	_, err := runCompose(t, docker, strings.NewReader("s.root\n"), "up", dir)

	if err == nil || !strings.Contains(err.Error(), "apply the migrations") {
		t.Fatalf("error = %v, want the pending grants to stop it", err)
	}
	if last := docker.calls[len(docker.calls)-1]; !reflect.DeepEqual(last, composeCall(dir, "", "run", "--rm", "migrate")) {
		t.Fatalf("last docker call = %q, want nothing after the migrations", last)
	}
}

func TestComposeUpGivesAwayOnlyTheFoldersTheImagesUserDoesNotOwn(t *testing.T) {
	dir, _ := newBackupProject(t)
	for _, tt := range []struct {
		name string
		user uint32
		want []string
	}{
		{"owned", uint32(os.Getuid()), nil},
		{"owned by another user", uint32(os.Getuid()) + 1, []string{secretsDir, storageDir}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := foldersNotOwnedBy(dir, tt.user); err != nil || !slices.Equal(got, tt.want) {
				t.Fatalf("folders = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestComposeUpRegistersTheProfileOfComposeInitOnlyAsTheFirstOperator(t *testing.T) {
	c := newComposeInstall(t)
	statement := "SELECT admin.register_operator('admin', '" + c.fingerprint(t) + "');\n"
	tests := []struct {
		name, home      string
		operators, want []string
		says            string
	}{
		{"no operator yet", c.home, nil, []string{statement}, "Operator profile admin registered.\n"},
		{"an operator already", c.home, []string{"other"}, []string{"other"}, ""},
		{"the profile kept on another machine", t.TempDir(), nil, nil, "kouadm operators link admin --output sql"},
		{"a profile of the same name for another install", newComposeInstall(t).home, nil, nil, "kouadm operators link admin --output sql"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeInstall{dir: c.project, initialized: true, masterKeys: 1, valid: []string{"s.api", "s.devices", "s.admin", "s.backup"}, granted: true, operators: tt.operators}
			if err := writeSettings(c.project, "API_MASTER_KEY_TOKEN=s.api", "DEVICES_MASTER_KEY_TOKEN=s.devices", "ADMIN_MASTER_KEY_TOKEN=s.admin", "BACKUP_MASTER_KEY_TOKEN=s.backup"); err != nil {
				t.Fatal(err)
			}
			var stdout strings.Builder

			err := execute(t.Context(), &session{home: tt.home, stdout: &stdout, stderr: io.Discard, run: f.run}, []string{"compose", "up", c.project})

			if err != nil || !slices.Equal(f.operators, tt.want) {
				t.Fatalf("up = %v, operators = %q, want %q", err, f.operators, tt.want)
			}
			if said := strings.TrimPrefix(stdout.String(), "Compose project "+c.project+" started: the services API and the devices API answer.\n"); !strings.Contains(said, tt.says) || (said == "") != (tt.says == "") {
				t.Fatalf("output = %q, want it to say %q", said, tt.says)
			}
		})
	}
}

func TestComposeUpFailsNamingTheAPIThatDoesNotAnswer(t *testing.T) {
	for _, service := range []string{"api", "devices"} {
		t.Run(service, func(t *testing.T) {
			dir := newFakeInstall(t, backupReadyEnv).dir

			_, err := runCompose(t, &fakeDocker{config: encryptedProject, silent: "//" + service + ":"}, nil, "up", dir)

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
		{"a release without OpenBao", plainProject, []string{"down"}, ""},
		{"OpenBao in the project", encryptedProject, []string{"down", "admin", "api", "devices", "migrate", "postgres"}, "OpenBao is left as it was, so the next kouadm compose up asks for its unseal key only if it is locked.\n"},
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
