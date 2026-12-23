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
	"syscall"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	answerSeconds = "120"
	untilAnswers  = `until wget -q -Y off -T 5 -O - "$0" 2>/dev/null; do sleep 1; done`
	needsToken    = "rerun with " + migrateTokenKey
	imagesUser    = 65532
)

type service struct {
	User        string
	Environment map[string]string
}

type project struct {
	Services    map[string]service
	backupToken masterKeyToken
	operator    string
}

func upCommand(s *session) *cobra.Command {
	return leaf(s, "up <dir>", "Start a project from compose init, giving its folders to the images' user, and check that both APIs answer, then register its first operator, setting up its OpenBao the first time, asking for the unseal key when OpenBao is locked, and for its root token to replace a missing or refused token or give a release new rights on the master key", upCompose, cmdline.ExactArgs("dir"))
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
	rootToken, err := s.prepareOpenBao(ctx, dir, p)
	if err != nil {
		return err
	}
	if err := s.startProject(ctx, dir, p, rootToken); err != nil {
		return err
	}
	if err := s.registerFirstOperator(ctx, dir, p.operator); err != nil {
		return fmt.Errorf("the install is started, but its first operator is not registered: %w", err)
	}
	if p.hasToken() {
		return nil
	}
	_, err = fmt.Fprintf(s.stdout, encryptedSteps, dir)
	return err
}

func (s session) ownFolders(ctx context.Context, dir string) error {
	folders, err := foldersNotOwnedBy(dir, imagesUser)
	if err != nil || len(folders) == 0 {
		return err
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	args := []string{"run", "--rm", "--no-deps", "--user", "root", "--entrypoint", "find"}
	targets := []string{"postgres"}
	for _, name := range folders {
		args = append(args, "--volume", filepath.Join(root, name)+":/"+name)
		targets = append(targets, "/"+name)
	}
	targets = append(targets, "-depth", "-exec", "chown", "-h", fmt.Sprintf("%d:%[1]d", imagesUser), "{}", "+")
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, append(args, targets...)...); err != nil {
		return fmt.Errorf("give %s to the images' user: %w", strings.Join(folders, " and "), err)
	}
	return nil
}

func foldersNotOwnedBy(dir string, user uint32) ([]string, error) {
	var folders []string
	for _, name := range []string{secretsDir, storageDir} {
		info, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Sys().(*syscall.Stat_t).Uid != user {
			folders = append(folders, name)
		}
	}
	return folders, nil
}

func (s session) startProject(ctx context.Context, dir string, p project, rootToken string, recreate ...string) error {
	if unset := p.unsetTokens(); p.usesOwnKeyService() && len(unset) > 0 {
		return fmt.Errorf("%s uses a key service of your own but leaves %s empty: set each in .env, then %s", dir, strings.Join(unset, ", "), setUpOpenBao(dir))
	}
	if p.Services["api"].User == "" {
		if err := s.ownFolders(ctx, dir); err != nil {
			return err
		}
	}
	var log string
	var err error
	if rootToken == "" {
		log, err = s.migrate(ctx, dir)
	}
	if rootToken != "" || err != nil && p.runsOpenBao() && strings.Contains(log, needsToken) {
		token, tokenErr := s.migrateToken(ctx, dir, rootToken)
		if tokenErr != nil {
			return tokenErr
		}
		_, err = s.migrate(ctx, dir, migrateTokenKey+"="+token)
	}
	if err != nil {
		return fmt.Errorf("apply the migrations: %w", err)
	}
	start := append([]string{"up", "-d"}, recreate...)
	if _, shipped := p.Services[openBaoService]; shipped && p.usesOwnKeyService() && len(recreate) == 0 {
		start = append(start, "--scale", openBaoService+"=0")
	}
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, start...); err != nil {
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
		kept = "OpenBao is left as it was, so the next kouadm compose up asks for its unseal key only if it is locked.\n"
	}
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, down...); err != nil {
		return fmt.Errorf("stop the install: %w", err)
	}
	_, err = fmt.Fprintf(s.stdout, "Compose project %s stopped, its data kept.\n%s", dir, kept)
	return err
}

func (s session) readProject(ctx context.Context, dir string) (project, error) {
	if err := checkInstall(dir); err != nil {
		return project{}, err
	}
	var config strings.Builder
	if err := s.dockerCompose(ctx, dir, nil, &config, "config", "--format", "json"); err != nil {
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
	p.backupToken = masterKeyToken{backupTokenKey, "-backup", envValue(env, backupTokenKey)}
	p.operator = envValue(env, operatorKey)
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
