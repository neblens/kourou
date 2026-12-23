package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	keysNotice = `OpenBao now prints its unseal key and its root token, once.
Save both in a password manager, never on this host: without the unseal key, every encrypted build is lost.
You paste both back next, and Kourou stays as it is until then.
Encryption cannot simply be switched off afterwards: every encrypted build, subscription and storage location must be deleted first.

`
	setUpRootAsk    = "Paste the OpenBao root token, nothing shows as you paste: "
	createMasterKey = readBaoToken + `{ bao read sys/mounts/` + openBaoMount + ` >/dev/null 2>&1 || bao secrets enable -path=` + openBaoMount + ` transit; } && bao write -f ` + openBaoMount + `/keys/` + openBaoKey
	findMasterKey   = readBaoToken + `bao read ` + openBaoMount + `/keys/` + openBaoKey
	createRenewable = `bao token create -orphan -policy="$0" -period=768h -field=token`
	createToken     = readBaoToken + createRenewable
	backupPolicy    = `path "sys/storage/raft/snapshot" { capabilities = ["read"] }
`
	createBackupToken = readBaoToken + writeBaoPolicy + createRenewable
	historyExists     = "SELECT to_regclass('admin.schema_migrations') IS NOT NULL"
	keyGranted        = "SELECT EXISTS (SELECT 1 FROM admin.schema_migrations WHERE name = 'key_service_grants')"
	forgetGrants      = "DO $$ BEGIN IF to_regclass('admin.schema_migrations') IS NOT NULL THEN DELETE FROM admin.schema_migrations WHERE name IN ('key_service_grants', 'admin_key_service_grant'); END IF; END $$"
	configuredSteps   = `OpenBao is set up: Kourou stores every new build encrypted.
Next:
  schedule kouadm compose bao renew %[1]s every week, since Kourou's four tokens expire after 32 days
  back up with kouadm compose backup %[1]s <archive>, which copies OpenBao but not its unseal key: keep that key apart from the archive
`
)

func configureCommand(s *session) *cobra.Command {
	return leaf(s, "configure <dir>", "Set up OpenBao so Kourou stores new builds encrypted: create the master key and the tokens, then restart Kourou with them, resuming where an interrupted run stopped", configureOpenBao, cmdline.ExactArgs("dir"))
}

func configureOpenBao(ctx context.Context, s session, args []string) error {
	dir := args[0]
	if err := s.checkTerminal(ctx); err != nil {
		return err
	}
	if err := checkInstall(dir); err != nil {
		return err
	}
	profiles, err := profilesWithOpenBao(dir)
	if err != nil {
		return err
	}
	var flags []string
	for _, profile := range profiles {
		flags = append(flags, "--profile", profile)
	}
	p, err := s.readProject(ctx, dir, flags...)
	if err != nil {
		return err
	}
	configured, err := p.alreadyConfigured(dir)
	if err != nil {
		return err
	}
	if err := s.dockerCompose(ctx, dir, nil, io.Discard, "run", "--rm", "migrate", "master-key"); err != nil {
		return fmt.Errorf("check the install's release can encrypt: %w: update the install with kouadm compose update first", err)
	}
	if err := writeSettings(dir, profilesKey+"="+strings.Join(profiles, ",")); err != nil {
		return err
	}
	if p, err = s.readProject(ctx, dir); err != nil {
		return err
	}
	tokens := p.masterKeyTokens()
	keyInUse, err := s.masterKeyInUse(ctx, dir, tokens)
	if err != nil {
		return err
	}
	if err := s.openOpenBao(ctx, dir, keyInUse); err != nil {
		return err
	}
	refused, err := s.refusedTokens(ctx, dir, tokens)
	if err != nil {
		return err
	}
	rootToken := ""
	settings := p.unsetAdminSettings()
	if !configured {
		settings = slices.Clone(openBaoSettings)
	}
	if len(refused) > 0 {
		if rootToken, err = s.readRootToken(ctx, setUpRootAsk); err != nil {
			return err
		}
		created, err := s.createTokens(ctx, dir, rootToken, keyInUse, refused)
		if err != nil {
			return err
		}
		settings = append(settings, created...)
		if keyInUse {
			if err := s.dockerCompose(ctx, dir, nil, io.Discard, postgresExec("psql", "-v", "ON_ERROR_STOP=1", "-c", forgetGrants)...); err != nil {
				return fmt.Errorf("have the migration write the policies of the tokens again: %w", err)
			}
		}
	}
	if len(settings) > 0 {
		if err := s.switchToOpenBao(ctx, dir, settings); err != nil {
			return err
		}
	}
	if p, err = s.readProject(ctx, dir); err != nil {
		return err
	}
	if p.checkMasterKey(dir) != nil || len(p.unsetAdminSettings()) > 0 {
		return fmt.Errorf("%s does not use the settings written to .env, so Kourou is not started: remove the MASTER_KEY variables from your shell and from compose.override.yaml, then rerun this command", dir)
	}
	if err := s.startProject(ctx, dir, p, rootToken); err != nil {
		return err
	}
	_, err = fmt.Fprintf(s.stdout, configuredSteps, dir)
	return err
}

func (s session) checkTerminal(ctx context.Context) error {
	if file, ok := s.stderr.(*os.File); ok {
		if err := s.run(ctx, nil, "stty", []string{"echo"}, file, io.Discard, io.Discard); err != nil {
			return errors.New("standard error is not a terminal, where OpenBao shows its keys: " + fromATerminal)
		}
	}
	if err := s.stty(ctx, "echo"); err != nil {
		return fmt.Errorf("find a terminal: %w: %s", err, fromATerminal)
	}
	return nil
}

func (p project) alreadyConfigured(dir string) (bool, error) {
	_, shipped := p.Services[openBaoService]
	_, passed := p.Services["admin"].Environment["ADMIN_MASTER_KEY_DRIVER"]
	if !shipped || !passed {
		return false, fmt.Errorf("%s has a Compose file from an older release: run kouadm compose update %[1]s first", dir)
	}
	if p.Services["api"].Environment["API_MASTER_KEY_DRIVER"] == "" {
		return false, nil
	}
	if !p.runsOpenBao() {
		return false, fmt.Errorf("%s already uses a key service other than its own bao service: %s", dir, externalKeyGuide)
	}
	return true, p.checkMasterKey(dir)
}

func profilesWithOpenBao(dir string) ([]string, error) {
	env, err := os.ReadFile(filepath.Join(dir, envName))
	if err != nil {
		return nil, err
	}
	profiles := envProfiles(env)
	if !slices.Contains(profiles, openBaoProfile) {
		profiles = append(profiles, openBaoProfile)
	}
	return profiles, nil
}

func (s session) masterKeyInUse(ctx context.Context, dir string, tokens []masterKeyToken) (bool, error) {
	if slices.ContainsFunc(tokens, func(t masterKeyToken) bool { return t.value != "" }) {
		return true, nil
	}
	for _, query := range []string{historyExists, keyGranted} {
		var answer strings.Builder
		if err := s.dockerCompose(ctx, dir, nil, &answer, postgresExec("psql", "-Atc", query)...); err != nil {
			return false, fmt.Errorf("find whether the database already uses a master key: %w", err)
		}
		if strings.TrimSpace(answer.String()) != "t" {
			return false, nil
		}
	}
	return true, nil
}

func writeSettings(dir string, settings ...string) error {
	info, err := installFile(dir, envName)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, envName)
	env, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, setting := range settings {
		env = withSetting(env, setting)
	}
	return replaceFile(rewrite{path, info, env})
}

func (s session) openOpenBao(ctx context.Context, dir string, keyInUse bool) error {
	state, err := s.runOpenBao(ctx, dir)
	if err != nil {
		return err
	}
	if !state.Initialized {
		if keyInUse {
			return fmt.Errorf("OpenBao is empty while this install already used a master key, so its volume was lost, and a new master key would open nothing stored before: restore its snapshot with %s", openBaoGuide)
		}
		if _, err := io.WriteString(s.stderr, keysNotice); err != nil {
			return err
		}
		if err := s.dockerCompose(ctx, dir, nil, s.stderr, "exec", "-T", openBaoService, "bao", "operator", "init", "-key-shares=1", "-key-threshold=1"); err != nil {
			return fmt.Errorf("initialize OpenBao: %w", err)
		}
	}
	err = s.unlockOpenBao(ctx, dir, state)
	if err != nil && !keyInUse {
		return fmt.Errorf("%w; if you did not save that key, start over with %s", err, openBaoGuide)
	}
	return err
}

func (s session) refusedTokens(ctx context.Context, dir string, tokens []masterKeyToken) ([]masterKeyToken, error) {
	var refused []masterKeyToken
	for _, token := range tokens {
		if token.value != "" {
			_, err := s.renewToken(ctx, dir, token)
			if err == nil {
				continue
			}
			if !errors.Is(err, errTokenRefused) {
				return nil, fmt.Errorf("renew %s: %w", token.name, err)
			}
			if _, err := fmt.Fprintf(s.stderr, "%s expired or was revoked: this command replaces it.\n", token.name); err != nil {
				return nil, err
			}
		}
		refused = append(refused, token)
	}
	return refused, nil
}

func (s session) createTokens(ctx context.Context, dir string, rootToken string, keyInUse bool, tokens []masterKeyToken) ([]string, error) {
	if keyInUse {
		_, err := s.runInOpenBao(ctx, dir, rootToken+"\n", findMasterKey)
		if errors.Is(err, errTokenRefused) {
			return nil, fmt.Errorf("find the master key with the root token: %w", err)
		}
		if err != nil {
			return nil, fmt.Errorf("find the master key %s: %w: this OpenBao is not the one that encrypted your builds, so restore its snapshot with %s", openBaoKey, err, openBaoGuide)
		}
	} else if _, err := s.runInOpenBao(ctx, dir, rootToken+"\n", createMasterKey); err != nil {
		return nil, fmt.Errorf("create the master key with the root token: %w", err)
	}
	var settings []string
	for _, token := range tokens {
		input, script := rootToken+"\n", createToken
		if token.name == backupTokenKey {
			input, script = input+backupPolicy, createBackupToken
		}
		value, err := s.runInOpenBao(ctx, dir, input, script, openBaoKey+token.policy)
		if err != nil {
			return nil, fmt.Errorf("create %s with the root token: %w", token.name, err)
		}
		settings = append(settings, token.name+"="+value)
	}
	return settings, nil
}

func (s session) switchToOpenBao(ctx context.Context, dir string, settings []string) error {
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "stop", "api", "devices", "admin"); err != nil {
		return fmt.Errorf("stop Kourou before it starts encrypting: %w", err)
	}
	if err := writeSettings(dir, settings...); err != nil {
		return fmt.Errorf("%w: Kourou is stopped, rerun this command to finish", err)
	}
	return nil
}
