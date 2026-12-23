package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	answerSeconds = "120"
	untilAnswers  = `until wget -q -Y off -T 5 -O - "$0" 2>/dev/null; do sleep 1; done`
	needsToken    = "rerun with " + migrateTokenKey
	olderNotice   = "%s has a Compose file from an older release, so Kourou starts as it is: run kouadm compose update %[1]s to change it.\n"
)

type service struct {
	Environment map[string]string
}

type project struct {
	Services    map[string]service
	backupToken masterKeyToken
}

func upCommand(s *session) *cobra.Command {
	return leaf(s, "up <dir>", "Start a project from compose init and check that both APIs answer, setting up its OpenBao when it has no key service, asking for the unseal key when OpenBao is locked, and for its root token to replace a missing or refused token or give a release new rights on the master key", upCompose, cmdline.ExactArgs("dir"))
}

func downCommand(s *session) *cobra.Command {
	return leaf(s, "down <dir>", "Stop a project from compose init and keep its data, leaving its OpenBao running, so the next up asks for no key", downCompose, cmdline.ExactArgs("dir"))
}

func upCompose(ctx context.Context, s session, args []string) error {
	dir := args[0]
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return err
	}
	ready, rootToken, err := s.prepareOpenBao(ctx, dir, p)
	if err != nil {
		return err
	}
	if err := s.startProject(ctx, dir, ready, rootToken); err != nil || p.hasKeyService() == ready.hasKeyService() {
		return err
	}
	_, err = fmt.Fprintf(s.stdout, encryptedSteps, dir)
	return err
}

func (s session) startProject(ctx context.Context, dir string, p project, rootToken string, recreate ...string) error {
	if unset := p.unsetKeySettings(); p.hasKeyService() && p.checkMasterKey(dir) != nil && len(unset) > 0 {
		return fmt.Errorf("%s uses a master key of your own but leaves %s empty: set each in .env, then %s", dir, strings.Join(unset, ", "), setUpOpenBao(dir))
	}
	var log string
	var err error
	if rootToken == "" {
		log, err = s.migrate(ctx, dir)
	}
	if rootToken != "" || err != nil && p.runsOpenBao() && strings.Contains(log, needsToken) {
		if err := p.checkMasterKey(dir); err != nil {
			return err
		}
		token, tokenErr := s.migrateToken(ctx, dir, rootToken)
		if tokenErr != nil {
			return tokenErr
		}
		_, err = s.migrate(ctx, dir, migrateTokenKey+"="+token)
	}
	if err != nil {
		return fmt.Errorf("apply the migrations: %w", err)
	}
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, append([]string{"up", "-d"}, recreate...)...); err != nil {
		return fmt.Errorf("start the install: %w", err)
	}
	if _, err := s.waitForAnswer(ctx, dir, "api", "http://api:3100/healthz"); err != nil {
		return err
	}
	if _, err := s.waitForAnswer(ctx, dir, "devices", "http://devices:3101/healthz"); err != nil {
		return err
	}
	_, err = fmt.Fprintf(s.stdout, "Compose project %s started: the services API and the devices API answer.\n", dir)
	return err
}

func downCompose(ctx context.Context, s session, args []string) error {
	dir := args[0]
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return err
	}
	down, kept := []string{"down"}, ""
	if p.runsOpenBao() {
		delete(p.Services, openBaoService)
		down = append(down, slices.Sorted(maps.Keys(p.Services))...)
		kept = "OpenBao keeps running, so the next kouadm compose up asks for no key unless it restarts.\n"
	}
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, down...); err != nil {
		return fmt.Errorf("stop the install: %w", err)
	}
	_, err = fmt.Fprintf(s.stdout, "Compose project %s stopped, its data kept.\n%s", dir, kept)
	return err
}

func (s session) readProject(ctx context.Context, dir string, flags ...string) (project, error) {
	if err := checkInstall(dir); err != nil {
		return project{}, err
	}
	var config strings.Builder
	if err := s.dockerCompose(ctx, dir, nil, &config, append(flags, "config", "--format", "json")...); err != nil {
		return project{}, fmt.Errorf("read the Compose project: %w", err)
	}
	var p project
	if err := json.Unmarshal([]byte(config.String()), &p); err != nil {
		return project{}, fmt.Errorf("read the Compose project: %w", err)
	}
	if len(p.Services) == 0 {
		return project{}, errors.New("read the Compose project: it holds no service")
	}
	env, err := os.ReadFile(filepath.Join(dir, envName))
	if err != nil {
		return project{}, err
	}
	if _, present := p.Services[openBaoService]; len(flags) == 0 && !present && slices.Contains(envProfiles(env), openBaoProfile) {
		return project{}, fmt.Errorf("%s turns OpenBao on in .env, but Compose leaves it out: remove COMPOSE_PROFILES from your shell, or run kouadm compose update %[1]s if its Compose file has no bao service", dir)
	}
	p.backupToken = masterKeyToken{backupTokenKey, "-backup", envValue(env, backupTokenKey)}
	return p, nil
}

func (s session) migrate(ctx context.Context, dir string, env ...string) (string, error) {
	var log strings.Builder
	err := s.run(ctx, env, "docker", composeArgs(dir, "run", "--rm", "migrate"), nil, io.Discard, io.MultiWriter(s.stderr, &log))
	return log.String(), err
}

func (s session) waitForAnswer(ctx context.Context, dir, service, url string) (string, error) {
	var body strings.Builder
	if err := s.dockerCompose(ctx, dir, nil, &body, "exec", "-T", "postgres", "timeout", answerSeconds, "sh", "-c", untilAnswers, url); err != nil {
		return "", fmt.Errorf("%s does not answer: run docker compose logs %s in %s to see why: %w", url, service, dir, err)
	}
	return body.String(), nil
}
