package cmd

import (
	"reflect"
	"strings"
	"testing"
)

const (
	refusedToken   = "Error renewing token: Error making API request.\n\nCode: 403. Errors:\n\n* permission denied\n"
	fixedToken     = "Error renewing token: Error making API request.\n\nCode: 400. Errors:\n\n* lease is not renewable\n"
	lockedOpenBao  = "Error renewing token: Error making API request.\n\nCode: 503. Errors:\n\n* Vault is sealed\n"
	apiRenewed     = "API_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.\n"
	devicesRenewed = "DEVICES_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.\n"
)

func renewCall(dir, token string) dockerCall {
	return composeCall(dir, token+"\n", "exec", "-T", "openbao", "sh", "-c", renewToken)
}

func TestBaoRenewRenewsEveryTokenAskingNothingAndKeepsThemOutOfArgumentsAndOutput(t *testing.T) {
	tests := []struct {
		name, env string
		renewed   []string
		out       string
	}{
		{"three tokens", backupTokenKey + "=s.backup\n", []string{"s.api", "s.devices", "s.backup"}, apiRenewed + devicesRenewed + "BACKUP_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.\n"},
		{"set up by hand without a backup token", "", []string{"s.api", "s.devices"}, apiRenewed + devicesRenewed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newFakeInstall(t, tt.env).dir
			docker := &fakeDocker{config: encryptedProject}

			out, err := runCompose(t, docker, nil, "bao", "renew", dir)

			want := []dockerCall{composeCall(dir, "", "config", "--format", "json")}
			for _, token := range tt.renewed {
				want = append(want, renewCall(dir, token))
			}
			if err != nil || !reflect.DeepEqual(docker.calls, want) {
				t.Fatalf("renew = %v, docker calls = %q, want %q", err, docker.calls, want)
			}
			if out != tt.out {
				t.Fatalf("output = %q, want %q", out, tt.out)
			}
		})
	}
}

func TestBaoRenewThatFailsSaysWhatToDo(t *testing.T) {
	const newToken = " expired or was revoked: to replace it, follow the guide Encrypt a Compose install with OpenBao"
	tests := []struct {
		name     string
		failures map[string]string
		out      string
		want     []string
	}{
		{"a refused token leaves the other renewed", map[string]string{"s.api": refusedToken}, devicesRenewed, []string{"API_MASTER_KEY_TOKEN" + newToken}},
		{"both tokens refused", map[string]string{"s.api": refusedToken, "s.devices": refusedToken}, "", []string{"API_MASTER_KEY_TOKEN" + newToken, "DEVICES_MASTER_KEY_TOKEN" + newToken}},
		{"a token that cannot be renewed leaves the other renewed", map[string]string{"s.api": fixedToken}, devicesRenewed, []string{"renew API_MASTER_KEY_TOKEN: "}},
		{"OpenBao locked", map[string]string{"s.api": lockedOpenBao, "s.devices": lockedOpenBao}, "", []string{"renew API_MASTER_KEY_TOKEN: ", "if OpenBao is locked or stopped, run kouadm compose up "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)

			out, err := runCompose(t, &fakeDocker{config: encryptedProject, renewFailures: tt.failures}, nil, "bao", "renew", dir)

			if out != tt.out {
				t.Fatalf("output = %q, want %q", out, tt.out)
			}
			for _, want := range tt.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want it to hold %q", err, want)
				}
			}
		})
	}
}

func TestBaoRenewWithNothingToRenewRunsNothingInAContainer(t *testing.T) {
	tests := []struct{ name, config, want string }{
		{"no encryption", plainProject, "runs no OpenBao"},
		{"OpenBao not set up yet", strings.Replace(encryptedProject, "s.devices", "", 1), "DEVICES_MASTER_KEY_TOKEN is not set: follow the guide Encrypt a Compose install with OpenBao"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &fakeDocker{config: tt.config}

			_, err := runCompose(t, docker, nil, "bao", "renew", dir)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to hold %q", err, tt.want)
			}
			if want := []dockerCall{composeCall(dir, "", "config", "--format", "json")}; !reflect.DeepEqual(docker.calls, want) {
				t.Fatalf("docker calls = %q, want %q", docker.calls, want)
			}
		})
	}
}
