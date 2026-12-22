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
	migratePolicy   = `path "<namespace>sys/policies/acl/<key>-api" { capabilities = ["create", "read", "update"] }
path "<namespace>sys/policies/acl/<key>-devices" { capabilities = ["create", "read", "update"] }
path "<namespace>sys/policies/acl/<key>-rewrap" { capabilities = ["create", "read", "update"] }
path "<mount>/keys/<key>" { capabilities = ["read"] }
path "<mount>/encrypt/<key>" { capabilities = ["update"] }
`
	openBaoService     = "bao"
	openBaoOrigin      = "http://" + openBaoService + ":8200"
	openBaoMount       = "transit"
	openBaoKey         = "kourou"
	openBaoProfile     = "openbao"
	profilesKey        = "COMPOSE_PROFILES"
	openBaoGuide       = "the guide Encrypt a Compose install with OpenBao"
	readBaoToken       = `read -r BAO_TOKEN && export BAO_TOKEN && `
	writeBaoPolicy     = `bao policy write "$0" - >/dev/null && `
	createMigrateToken = readBaoToken + writeBaoPolicy + `bao token create -policy="$0" -ttl=15m -field=token`
)

var openBaoSettings = []string{
	"API_MASTER_KEY_DRIVER=transit",
	"API_MASTER_KEY_URL=" + openBaoOrigin + "/v1/" + openBaoMount,
	"API_MASTER_KEY_NAME=" + openBaoKey,
	"DEVICES_MASTER_KEY_DRIVER=transit",
	"DEVICES_MASTER_KEY_URL=" + openBaoOrigin + "/v1/" + openBaoMount,
	"DEVICES_MASTER_KEY_NAME=" + openBaoKey,
}

type openBaoState struct{ Initialized, Sealed bool }

type openBao struct{ service, origin, namespace, mount, key string }

func envProfiles(env []byte) []string {
	return strings.FieldsFunc(strings.ReplaceAll(envValue(env, profilesKey), " ", ""), func(r rune) bool { return r == ',' })
}

func (b openBao) setUp(dir string) string {
	if b.service == openBaoService {
		return "run kouadm compose bao configure " + dir
	}
	return "follow " + openBaoGuide
}

func (p project) openBao() (openBao, bool) {
	env := p.Services["api"].Environment
	address, err := url.Parse(env["API_MASTER_KEY_URL"])
	if err != nil || env["API_MASTER_KEY_DRIVER"] != "transit" {
		return openBao{}, false
	}
	service := address.Hostname()
	if _, inProject := p.Services[service]; !inProject {
		return openBao{}, false
	}
	mount := strings.Trim(strings.TrimPrefix(address.Path, "/v1/"), "/")
	namespace := strings.TrimPrefix(strings.Trim(p.Services["migrate"].Environment["MIGRATE_MASTER_KEY_NAMESPACE"], "/")+"/", "/")
	return openBao{service, address.Scheme + "://" + address.Host, namespace, mount, env["API_MASTER_KEY_NAME"]}, true
}

func (s session) startOpenBao(ctx context.Context, dir string, bao openBao) error {
	state, err := s.runOpenBao(ctx, dir, bao)
	if err != nil {
		return err
	}
	if !state.Initialized {
		return fmt.Errorf("OpenBao in the %s service is not initialized: %s", bao.service, bao.setUp(dir))
	}
	return s.unlockOpenBao(ctx, dir, bao, state)
}

func (s session) runOpenBao(ctx context.Context, dir string, bao openBao) (openBaoState, error) {
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "up", "-d", "postgres", bao.service); err != nil {
		return openBaoState{}, fmt.Errorf("start OpenBao: %w", err)
	}
	return s.readOpenBao(ctx, dir, bao)
}

func (s session) readOpenBao(ctx context.Context, dir string, bao openBao) (openBaoState, error) {
	reply, err := s.waitForAnswer(ctx, dir, bao.service, bao.origin+"/v1/sys/seal-status")
	if err != nil {
		return openBaoState{}, err
	}
	var state openBaoState
	if err := json.Unmarshal([]byte(reply), &state); err != nil {
		return openBaoState{}, fmt.Errorf("read the state of OpenBao: %w", err)
	}
	return state, nil
}

func (s session) unlockOpenBao(ctx context.Context, dir string, bao openBao, state openBaoState) error {
	for state.Sealed {
		if _, err := io.WriteString(s.stderr, lockedNotice); err != nil {
			return err
		}
		if err := s.dockerCompose(ctx, dir, s.stdin, s.stderr, "exec", bao.service, "bao", "operator", "unseal"); err != nil {
			return fmt.Errorf("unlock OpenBao: %w: this takes a terminal and the unseal key OpenBao printed when it was set up", err)
		}
		var err error
		if state, err = s.readOpenBao(ctx, dir, bao); err != nil {
			return err
		}
	}
	_, err := s.waitForAnswer(ctx, dir, bao.service, bao.origin+"/v1/sys/health")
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

func (s session) migrateToken(ctx context.Context, dir string, bao openBao, rootToken string) (string, error) {
	if rootToken == "" {
		var err error
		if rootToken, err = s.readRootToken(ctx, rootTokenAsk); err != nil {
			return "", err
		}
	}
	policy := strings.NewReplacer("<namespace>", bao.namespace, "<mount>", bao.mount, "<key>", bao.key).Replace(migratePolicy)
	token, err := s.runInOpenBao(ctx, dir, bao, rootToken+"\n"+policy, createMigrateToken, bao.key+"-migrate")
	if err != nil {
		return "", fmt.Errorf("create the migration's token with the root token: %w", err)
	}
	return token, nil
}

func (s session) runInOpenBao(ctx context.Context, dir string, bao openBao, input, script string, args ...string) (string, error) {
	var out, log strings.Builder
	command := composeArgs(dir, append([]string{"exec", "-T", bao.service, "sh", "-c", script}, args...)...)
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
