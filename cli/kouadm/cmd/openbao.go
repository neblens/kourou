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
	fromATerminal   = "run kouadm compose up from a terminal"
	lockedNotice    = "OpenBao is locked: paste its unseal key, nothing shows as you paste.\n"
	rootTokenAsk    = "The migration needs new rights on the master key: paste the OpenBao root token, nothing shows as you paste: "
	migratePolicy   = `path "<namespace>sys/policies/acl/<key>-api" { capabilities = ["create", "read", "update"] }
path "<namespace>sys/policies/acl/<key>-devices" { capabilities = ["create", "read", "update"] }
path "<namespace>sys/policies/acl/<key>-rewrap" { capabilities = ["create", "read", "update"] }
path "<mount>/keys/<key>" { capabilities = ["read"] }
path "<mount>/encrypt/<key>" { capabilities = ["update"] }
`
	openBaoGuide       = "the guide Encrypt a Compose install with OpenBao"
	readBaoToken       = `read -r BAO_TOKEN && export BAO_TOKEN && `
	createMigrateToken = readBaoToken + `bao policy write "$0" - >/dev/null && bao token create -policy="$0" -ttl=15m -field=token`
)

type openBao struct{ service, origin, namespace, mount, key string }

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
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "up", "-d", "postgres", bao.service); err != nil {
		return fmt.Errorf("start OpenBao: %w", err)
	}
	for {
		reply, err := s.waitForAnswer(ctx, dir, bao.service, bao.origin+"/v1/sys/seal-status")
		if err != nil {
			return err
		}
		var status struct{ Initialized, Sealed bool }
		if err := json.Unmarshal([]byte(reply), &status); err != nil {
			return fmt.Errorf("read the state of OpenBao: %w", err)
		}
		if !status.Initialized {
			return fmt.Errorf("OpenBao in the %s service is not initialized: finish %s first", bao.service, openBaoGuide)
		}
		if !status.Sealed {
			break
		}
		if _, err := io.WriteString(s.stderr, lockedNotice); err != nil {
			return err
		}
		if err := s.dockerCompose(ctx, dir, s.stdin, s.stderr, "exec", bao.service, "bao", "operator", "unseal"); err != nil {
			return fmt.Errorf("unlock OpenBao: %w: %s, with the unseal key OpenBao printed when it was set up", err, fromATerminal)
		}
	}
	_, err := s.waitForAnswer(ctx, dir, bao.service, bao.origin+"/v1/sys/health")
	return err
}

func (s session) migrateToken(ctx context.Context, dir string, bao openBao) (string, error) {
	rootToken, err := s.readHidden(ctx, rootTokenAsk)
	if err != nil {
		return "", fmt.Errorf("read the root token: %w", err)
	}
	if rootToken == "" {
		return "", errors.New("read the root token: empty")
	}
	policy := strings.NewReplacer("<namespace>", bao.namespace, "<mount>", bao.mount, "<key>", bao.key).Replace(migratePolicy)
	var token strings.Builder
	if err := s.dockerCompose(ctx, dir, strings.NewReader(rootToken+"\n"+policy), &token, "exec", "-T", bao.service, "sh", "-c", createMigrateToken, bao.key+"-migrate"); err != nil {
		return "", fmt.Errorf("create the migration's token with the root token: %w", err)
	}
	return strings.TrimSpace(token.String()), nil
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
