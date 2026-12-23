package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	migrateTokenKey = "MIGRATE_MASTER_KEY_TOKEN"
	fromATerminal   = "run this command from a terminal"
	lockedNotice    = "OpenBao is locked: paste its unseal key, nothing shows as you paste.\n"
	rootTokenAsk    = "The migration needs new rights on the master key: paste the OpenBao root token, nothing shows as you paste: "
	migratePolicy   = `path "sys/policies/acl/` + openBaoKey + `-api" { capabilities = ["create", "read", "update"] }
path "sys/policies/acl/` + openBaoKey + `-devices" { capabilities = ["create", "read", "update"] }
path "sys/policies/acl/` + openBaoKey + `-rewrap" { capabilities = ["create", "read", "update"] }
path "sys/policies/acl/` + openBaoKey + `-admin" { capabilities = ["create", "read", "update"] }
path "` + openBaoMount + `/keys/` + openBaoKey + `" { capabilities = ["read"] }
path "` + openBaoMount + `/encrypt/` + openBaoKey + `" { capabilities = ["update"] }
`
	openBaoService     = "bao"
	openBaoOrigin      = "http://" + openBaoService + ":8200"
	openBaoMount       = "transit"
	openBaoKey         = "kourou"
	openBaoTransit     = openBaoOrigin + "/v1/" + openBaoMount
	openBaoGuide       = "the guide Recover the OpenBao of a Compose install"
	readBaoToken       = `read -r BAO_TOKEN && export BAO_TOKEN && `
	writeBaoPolicy     = `bao policy write "$0" - >/dev/null && `
	createMigrateToken = readBaoToken + writeBaoPolicy + `bao token create -policy="$0" -ttl=15m -explicit-max-ttl=15m -field=token`
)

var masterKeyServices = []string{"api", "devices", "admin"}

type openBaoState struct{ Initialized, Sealed bool }

func setUpOpenBao(dir string) string {
	return "run kouadm compose up " + dir
}

func (p project) masterKeyURL() string {
	return p.Services["api"].Environment["API_MASTER_KEY_URL"]
}

func (p project) hasKeyService() bool {
	return p.masterKeyURL() != ""
}

func (p project) runsOpenBao() bool {
	address, err := url.Parse(p.masterKeyURL())
	return err == nil && address.Hostname() == openBaoService
}

func (p project) usesOwnKeyService() bool {
	return p.hasKeyService() && !p.runsOpenBao()
}

func (p project) checkMasterKey(dir string) error {
	for _, name := range masterKeyServices {
		env, prefix := p.Services[name].Environment, strings.ToUpper(name)+"_MASTER_KEY_"
		if env[prefix+"URL"] != openBaoTransit || env[prefix+"NAME"] != openBaoKey {
			return fmt.Errorf("%s points its %s service at another master key than the one kouadm manages: remove MASTER_KEY_URL and MASTER_KEY_NAME from .env and from your shell, and %[3]sURL and %[3]sNAME from compose.override.yaml", dir, name, prefix)
		}
	}
	return nil
}

func (p project) unsetTokens() []string {
	var unset []string
	for _, token := range p.masterKeyTokens() {
		if token.value == "" && token.name != backupTokenKey {
			unset = append(unset, token.name)
		}
	}
	return unset
}

func (s session) startOpenBao(ctx context.Context, dir string) error {
	state, err := s.runOpenBao(ctx, dir)
	if err != nil {
		return err
	}
	if !state.Initialized {
		return fmt.Errorf("OpenBao is not initialized: %s", setUpOpenBao(dir))
	}
	return s.unlockOpenBao(ctx, dir, state)
}

func (s session) runOpenBao(ctx context.Context, dir string) (openBaoState, error) {
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "up", "-d", "--wait", "postgres", openBaoService); err != nil {
		return openBaoState{}, fmt.Errorf("start OpenBao: %w", err)
	}
	return s.readOpenBao(ctx, dir)
}

func (s session) readOpenBao(ctx context.Context, dir string) (openBaoState, error) {
	reply, err := s.waitForAnswer(ctx, dir, openBaoService, openBaoOrigin+"/v1/sys/seal-status")
	if err != nil {
		return openBaoState{}, err
	}
	var state openBaoState
	if err := json.Unmarshal([]byte(reply), &state); err != nil {
		return openBaoState{}, fmt.Errorf("read the state of OpenBao: %w", err)
	}
	return state, nil
}

func (s session) unlockOpenBao(ctx context.Context, dir string, state openBaoState) error {
	for state.Sealed {
		if _, err := io.WriteString(s.stderr, lockedNotice); err != nil {
			return err
		}
		if err := s.dockerCompose(ctx, dir, s.stdin, s.stderr, "exec", openBaoService, "bao", "operator", "unseal"); err != nil {
			return fmt.Errorf("unlock OpenBao: %w: this takes a terminal and the unseal key OpenBao printed when it was set up", err)
		}
		var err error
		if state, err = s.readOpenBao(ctx, dir); err != nil {
			return err
		}
	}
	_, err := s.waitForAnswer(ctx, dir, openBaoService, openBaoOrigin+"/v1/sys/health")
	return err
}

func (s session) readRootToken(ctx context.Context, ask string) (string, error) {
	rootToken, err := s.readHidden(ctx, ask)
	if err == nil && rootToken == "" {
		err = errors.New("empty")
	}
	if err != nil {
		return "", fmt.Errorf("read the root token: %w", err)
	}
	return rootToken, nil
}

func (s session) migrateToken(ctx context.Context, dir string, rootToken string) (string, error) {
	if rootToken == "" {
		var err error
		if rootToken, err = s.readRootToken(ctx, rootTokenAsk); err != nil {
			return "", err
		}
	}
	token, err := s.runInOpenBao(ctx, dir, rootToken+"\n"+migratePolicy, createMigrateToken, openBaoKey+"-migrate")
	if err != nil {
		return "", fmt.Errorf("create the migration's token with the root token: %w", err)
	}
	return token, nil
}

func (s session) runInOpenBao(ctx context.Context, dir string, input, script string, args ...string) (string, error) {
	var out, log strings.Builder
	command := composeArgs(dir, append([]string{"exec", "-T", openBaoService, "sh", "-c", script}, args...)...)
	if err := s.run(ctx, nil, "docker", command, strings.NewReader(input), &out, &log); err != nil {
		if strings.Contains(log.String(), tokenRefused) {
			err = errTokenRefused
		}
		_, writeErr := io.WriteString(s.stderr, log.String())
		return "", errors.Join(err, writeErr)
	}
	return strings.TrimSpace(out.String()), nil
}

func (s session) readHidden(ctx context.Context, ask string) (secret string, err error) {
	if err := s.stty(ctx, "-echo"); err != nil {
		return "", fmt.Errorf("hide what you type: %w: %s", err, fromATerminal)
	}
	defer func() {
		_, _ = io.WriteString(s.stderr, "\n")
		err = errors.Join(err, s.stty(context.WithoutCancel(ctx), "echo"))
	}()
	if _, err := io.WriteString(s.stderr, ask); err != nil {
		return "", err
	}
	stdinLeftOpen := struct{ io.Reader }{s.stdin}
	return cmdline.ReadLine(ctx, stdinLeftOpen)
}

func (s session) stty(ctx context.Context, mode string) error {
	return s.run(ctx, nil, "stty", []string{mode}, s.stdin, s.stderr, s.stderr)
}
