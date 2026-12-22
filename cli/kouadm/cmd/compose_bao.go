package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	backupTokenKey = "BACKUP_MASTER_KEY_TOKEN"
	renewToken     = readBaoToken + `bao token renew -format=json`
	tokenRefused   = "Code: 403"
)

var errTokenRefused = errors.New("OpenBao refused the token")

type masterKeyToken struct{ name, policy, value string }

func baoCommand(s *session) *cobra.Command {
	return cmdline.Group("bao", "Set up and look after the OpenBao of a project from compose init",
		configureCommand(s),
		disableCommand(s),
		rotateCommand(s),
		leaf(s, "renew <dir>", "Renew the tokens Kourou uses the master key with and the one compose backup copies OpenBao with, asking nothing, so a weekly scheduled task can run it", renewTokens, cmdline.ExactArgs("dir")),
	)
}

func renewTokens(ctx context.Context, s session, args []string) error {
	dir := args[0]
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return err
	}
	bao, encrypted := p.openBao()
	if !encrypted {
		return fmt.Errorf("%s runs no OpenBao, so it has no token to renew", dir)
	}
	tokens := slices.DeleteFunc(p.masterKeyTokens(), func(t masterKeyToken) bool { return t.name == backupTokenKey && t.value == "" })
	for _, token := range tokens {
		if err := token.checkSet(dir, bao); err != nil {
			return err
		}
	}
	var failed error
	for _, token := range tokens {
		validity, err := s.renewOrExplain(ctx, dir, bao, token)
		if err == nil {
			_, err = fmt.Fprintf(s.stdout, "%s renewed, valid for %s.\n", token.name, validity)
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

func (p project) masterKeyTokens() []masterKeyToken {
	return []masterKeyToken{
		{"API_MASTER_KEY_TOKEN", "-api", p.Services["api"].Environment["API_MASTER_KEY_TOKEN"]},
		{"DEVICES_MASTER_KEY_TOKEN", "-devices", p.Services["devices"].Environment["DEVICES_MASTER_KEY_TOKEN"]},
		p.backupToken,
	}
}

func (t masterKeyToken) checkSet(dir string, bao openBao) error {
	if t.value == "" {
		return fmt.Errorf("%s is not set: %s", t.name, bao.setUp(dir))
	}
	return nil
}

func (s session) renewOrExplain(ctx context.Context, dir string, bao openBao, token masterKeyToken) (time.Duration, error) {
	validity, err := s.renewToken(ctx, dir, bao, token)
	if errors.Is(err, errTokenRefused) {
		return 0, fmt.Errorf("%s expired or was revoked: to replace it, %s", token.name, bao.setUp(dir))
	}
	if err != nil {
		return 0, fmt.Errorf("renew %s: %w: if OpenBao is locked or stopped, run kouadm compose up %s from a terminal", token.name, err, dir)
	}
	return validity, nil
}

func (s session) renewToken(ctx context.Context, dir string, bao openBao, token masterKeyToken) (time.Duration, error) {
	reply, err := s.runInOpenBao(ctx, dir, bao, token.value+"\n", renewToken)
	if err != nil {
		return 0, err
	}
	var renewed struct {
		Auth struct {
			LeaseDuration time.Duration `json:"lease_duration"`
		}
	}
	if err := json.Unmarshal([]byte(reply), &renewed); err != nil {
		return 0, fmt.Errorf("read the reply of OpenBao: %w", err)
	}
	return renewed.Auth.LeaseDuration * time.Second, nil
}
