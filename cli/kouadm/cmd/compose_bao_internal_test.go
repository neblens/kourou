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
	adminRenewed   = "ADMIN_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.\n"
	backupRenewed  = "BACKUP_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.\n"
)

func renewCall(dir, token string) dockerCall {
	return composeCall(dir, token+"\n", "exec", "-T", "bao", "sh", "-c", renewToken)
}

func TestBaoRenewRenewsEveryTokenAskingNothingAndKeepsThemOutOfArgumentsAndOutput(t *testing.T) {
	dir := newFakeInstall(t, backupReadyEnv).dir
	docker := &fakeDocker{config: encryptedProject}

	out, err := runCompose(t, docker, nil, "bao", "renew", dir)

	want := []dockerCall{composeCall(dir, "", "config", "--format", "json"), renewCall(dir, "s.api"), renewCall(dir, "s.devices"), renewCall(dir, "s.admin"), renewCall(dir, "s.backup")}
	if err != nil || !reflect.DeepEqual(docker.calls, want) {
		t.Fatalf("renew = %v, docker calls = %q, want %q", err, docker.calls, want)
	}
	if want := apiRenewed + devicesRenewed + adminRenewed + backupRenewed; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestBaoRenewThatFailsSaysWhatToDo(t *testing.T) {
	const newToken = " expired or was revoked: to replace it, run kouadm compose bao configure "
	tests := []struct {
		name     string
		unset    string
		failures map[string]string
		out      string
		want     []string
	}{
		{"a token that is not set leaves the others renewed", "s.admin", nil, apiRenewed + devicesRenewed + backupRenewed, []string{"ADMIN_MASTER_KEY_TOKEN is not set: run kouadm compose bao configure "}},
		{"a refused token leaves the others renewed", "", map[string]string{"s.api": refusedToken}, devicesRenewed + adminRenewed + backupRenewed, []string{"API_MASTER_KEY_TOKEN" + newToken}},
		{"two tokens refused", "", map[string]string{"s.api": refusedToken, "s.devices": refusedToken}, adminRenewed + backupRenewed, []string{"API_MASTER_KEY_TOKEN" + newToken, "DEVICES_MASTER_KEY_TOKEN" + newToken}},
		{"a token that cannot be renewed leaves the others renewed", "", map[string]string{"s.api": fixedToken}, devicesRenewed + adminRenewed + backupRenewed, []string{"renew API_MASTER_KEY_TOKEN: "}},
		{"OpenBao locked", "", map[string]string{"s.api": lockedOpenBao, "s.devices": lockedOpenBao, "s.admin": lockedOpenBao, "s.backup": lockedOpenBao}, "", []string{"renew API_MASTER_KEY_TOKEN: ", "if OpenBao is locked or stopped, run kouadm compose up "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newFakeInstall(t, backupReadyEnv).dir

			out, err := runCompose(t, &fakeDocker{config: strings.Replace(encryptedProject, tt.unset, "", 1), renewFailures: tt.failures}, nil, "bao", "renew", dir)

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

func TestBaoRenewWithoutOpenBaoRunsNothingInAContainer(t *testing.T) {
	dir, _ := newBackupProject(t)
	docker := &fakeDocker{config: plainProject}

	_, err := runCompose(t, docker, nil, "bao", "renew", dir)

	if err == nil || !strings.Contains(err.Error(), "runs no OpenBao") {
		t.Fatalf("error = %v, want a refusal", err)
	}
	if want := []dockerCall{composeCall(dir, "", "config", "--format", "json")}; !reflect.DeepEqual(docker.calls, want) {
		t.Fatalf("docker calls = %q, want %q", docker.calls, want)
	}
}
