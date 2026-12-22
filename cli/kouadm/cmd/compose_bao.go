package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	renewToken   = readBaoToken + `bao token renew -format=json`
	tokenRefused = "Code: 403"
)

type masterKeyToken struct{ name, value string }

func baoCommand(s *session) *cobra.Command {
	return cmdline.Group("bao", "Look after the OpenBao of a project from compose init",
		leaf(s, "renew <dir>", "Renew the two tokens Kourou uses the master key with, asking nothing, so a weekly scheduled task can run it", renewTokens, cmdline.ExactArgs("dir")),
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
	tokens, err := p.masterKeyTokens()
	if err != nil {
		return err
	}
	var failed error
	for _, token := range tokens {
		validity, err := s.renewToken(ctx, dir, bao, token)
		if err == nil {
			_, err = fmt.Fprintf(s.stdout, "%s renewed, valid for %s.\n", token.name, validity)
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

func (p project) masterKeyTokens() ([]masterKeyToken, error) {
	tokens := []masterKeyToken{
		{"API_MASTER_KEY_TOKEN", p.Services["api"].Environment["API_MASTER_KEY_TOKEN"]},
		{"DEVICES_MASTER_KEY_TOKEN", p.Services["devices"].Environment["DEVICES_MASTER_KEY_TOKEN"]},
	}
	for _, token := range tokens {
		if token.value == "" {
			return nil, fmt.Errorf("%s is not set: finish %s first", token.name, openBaoGuide)
		}
	}
	return tokens, nil
}

func (s session) renewToken(ctx context.Context, dir string, bao openBao, token masterKeyToken) (time.Duration, error) {
	var reply, log strings.Builder
	args := composeArgs(dir, "exec", "-T", bao.service, "sh", "-c", renewToken)
	if err := s.run(ctx, nil, "docker", args, strings.NewReader(token.value+"\n"), &reply, io.MultiWriter(s.stderr, &log)); err != nil {
		if strings.Contains(log.String(), tokenRefused) {
			return 0, fmt.Errorf("%s expired or was revoked: create a new one with %s", token.name, openBaoGuide)
		}
		return 0, fmt.Errorf("renew %s: %w: if OpenBao is locked or stopped, run kouadm compose up %s from a terminal", token.name, err, dir)
	}
	var renewed struct {
		Auth struct {
			LeaseDuration time.Duration `json:"lease_duration"`
		}
	}
	if err := json.Unmarshal([]byte(reply.String()), &renewed); err != nil {
		return 0, fmt.Errorf("renew %s: read the reply of OpenBao: %w", token.name, err)
	}
	return renewed.Auth.LeaseDuration * time.Second, nil
}
