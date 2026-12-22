package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	encryptedData = `SELECT format('  %s (%s): builds: %s, uploads in progress: %s, subscriptions: %s', o.name, e.organization_id,
  count(*) FILTER (WHERE e.kind = 'build'), count(*) FILTER (WHERE e.kind = 'upload'), count(*) FILTER (WHERE e.kind = 'subscription'))
FROM (
  SELECT m.organization_id, CASE WHEN b.size IS NULL THEN 'upload' ELSE 'build' END AS kind
  FROM api.builds b JOIN api.versions v ON v.id = b.version_id JOIN api.models m ON m.id = v.model_id
  WHERE b.data_key IS NOT NULL
  UNION ALL
  SELECT organization_id, 'subscription' FROM api.subscriptions WHERE wrapped_secret IS NOT NULL
) e LEFT JOIN admin.organizations o ON o.id = e.organization_id
GROUP BY o.name, e.organization_id ORDER BY o.name, e.organization_id`
	disabledSteps = `Encryption is off: Kourou stores every new build and subscription secret in plaintext.
`
	removedOpenBao = `OpenBao is removed and its volume is kept: with it and the same unseal key, kouadm compose bao configure %s turns encryption on again.
`
	keptOpenBao = `OpenBao still runs: to stop it, remove the %s service from your Compose file, then run docker compose --project-directory %s up -d --remove-orphans, which keeps its volume.
`
)

var masterKeySettings = regexp.MustCompile(`(?m)^[ \t]*(export[ \t]+)?(API|DEVICES|MIGRATE|BACKUP)_MASTER_KEY_.*\n?`)

func disableCommand(s *session) *cobra.Command {
	return leaf(s, "disable <dir>", "Turn encryption off and restart Kourou without OpenBao, asking for no key or token, once no encrypted build, upload or subscription is left, or else count them per organization and change nothing", disableOpenBao, cmdline.ExactArgs("dir"))
}

func disableOpenBao(ctx context.Context, s session, args []string) error {
	dir := args[0]
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return err
	}
	bao, encrypted := p.openBao()
	if !encrypted {
		return fmt.Errorf("%s runs no OpenBao of its own, so this command has nothing to turn off: if an earlier run was cut off, finish it with kouadm compose up %[1]s", dir)
	}
	unencrypted, err := s.previewWithoutMasterKey(ctx, dir, bao)
	if err != nil {
		return err
	}
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "up", "-d", "--wait", "postgres"); err != nil {
		return fmt.Errorf("start Postgres: %w", err)
	}
	if err := s.checkNothingEncrypted(ctx, dir); err != nil {
		return err
	}
	if err := s.forgetMasterKey(ctx, dir, bao); err != nil {
		if startErr := s.dockerCompose(context.WithoutCancel(ctx), dir, nil, s.stderr, "start", "api"); startErr != nil {
			err = errors.Join(err, fmt.Errorf("start the services API again: %w", startErr))
		}
		return err
	}
	return s.restartWithoutOpenBao(ctx, dir, unencrypted, bao)
}

func (s session) previewWithoutMasterKey(ctx context.Context, dir string, bao openBao) (p project, err error) {
	env, err := os.ReadFile(filepath.Join(dir, envName))
	if err != nil {
		return project{}, err
	}
	folder, err := filepath.Abs(dir)
	if err != nil {
		return project{}, err
	}
	preview, err := os.CreateTemp(folder, envName+"-*")
	if err != nil {
		return project{}, err
	}
	defer func() { err = errors.Join(err, os.Remove(preview.Name())) }()
	_, err = preview.Write(withoutMasterKey(env, bao))
	if err = errors.Join(err, preview.Close()); err != nil {
		return project{}, err
	}
	if p, err = s.readProject(ctx, dir, "--env-file", preview.Name()); err != nil {
		return project{}, err
	}
	for _, name := range []string{"api", "devices"} {
		for variable, value := range p.Services[name].Environment {
			if value != "" && strings.Contains(variable, "_MASTER_KEY_") {
				return project{}, fmt.Errorf("%s gets %s from outside .env, so encryption stays on: remove the MASTER_KEY variables from your shell and from compose.override.yaml, then rerun this command", dir, variable)
			}
		}
	}
	return p, nil
}

func (s session) checkNothingEncrypted(ctx context.Context, dir string) error {
	var found strings.Builder
	if err := s.dockerCompose(ctx, dir, nil, &found, postgresExec("psql", "-Atc", encryptedData)...); err != nil {
		return fmt.Errorf("count what is encrypted: %w: encryption stays on", err)
	}
	if found.Len() > 0 {
		return fmt.Errorf("%s still stores encrypted data, so encryption stays on:\n%shave each organization delete these builds and subscriptions and cancel these uploads, an expired one clearing within 10 minutes while Kourou runs, then rerun this command", dir, found.String())
	}
	return nil
}

func (s session) forgetMasterKey(ctx context.Context, dir string, bao openBao) error {
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "stop", "api"); err != nil {
		return fmt.Errorf("stop the services API: %w", err)
	}
	if err := s.checkNothingEncrypted(ctx, dir); err != nil {
		return err
	}
	return rewriteEnv(dir, func(env []byte) []byte { return withoutMasterKey(env, bao) })
}

func withoutMasterKey(env []byte, bao openBao) []byte {
	kept := masterKeySettings.ReplaceAll(env, nil)
	if bao.service != openBaoService {
		return kept
	}
	profiles := slices.DeleteFunc(envProfiles(kept), func(profile string) bool { return profile == openBaoProfile })
	return withSetting(kept, profilesKey+"="+strings.Join(profiles, ","))
}

func (s session) restartWithoutOpenBao(ctx context.Context, dir string, p project, bao openBao) error {
	remove := []string{"--profile", openBaoProfile, "rm", "-sf", openBaoService}
	finish, last := "run kouadm compose up "+dir, fmt.Sprintf(keptOpenBao, bao.service, dir)
	if bao.service == openBaoService {
		finish += ", then docker " + strings.Join(composeArgs(dir, remove...), " ")
		last = fmt.Sprintf(removedOpenBao, dir)
	}
	if err := s.startProject(ctx, dir, p, ""); err != nil {
		return fmt.Errorf("%w: encryption is off in .env, but Kourou did not restart: fix what is printed above, then %s", err, finish)
	}
	if bao.service == openBaoService {
		if err := s.dockerCompose(ctx, dir, nil, s.stderr, remove...); err != nil {
			return fmt.Errorf("remove OpenBao: %w: Kourou runs without encryption: to finish, %s", err, finish)
		}
	}
	_, err := fmt.Fprint(s.stdout, disabledSteps, last)
	return err
}
