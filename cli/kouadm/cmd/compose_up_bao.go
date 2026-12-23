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
)

const (
	keysNotice = `OpenBao now prints its unseal key and its root token, once.
Save both in a password manager, never on this host: without the unseal key, every encrypted build is lost.
You paste both back next, and Kourou stays as it is until then.

`
	setUpRootAsk    = "Paste the OpenBao root token, nothing shows as you paste: "
	keptBackupToken = "%v: BACKUP_MASTER_KEY_TOKEN is not replaced, so Kourou starts but kouadm compose backup fails until you run kouadm compose up %s from a terminal and paste the root token.\n"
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
	encryptedSteps    = `OpenBao is set up: Kourou stores every new build encrypted.
Next:
  back up with sudo kouadm compose backup %[1]s <archive> at least every 32 days, or its token expires: the archive copies OpenBao but not its unseal key, so keep that key apart from it
`
)

func (s session) prepareOpenBao(ctx context.Context, dir string, p project) (project, string, error) {
	if p.usesOwnKeyService() {
		return p, "", nil
	}
	ships, err := s.shipsOpenBao(ctx, dir, p)
	if err != nil {
		return project{}, "", err
	}
	if !ships {
		_, err = fmt.Fprintf(s.stderr, olderNotice, dir)
		return p, "", err
	}
	if p.namesOpenBao() && p.checkMasterKey(dir) != nil {
		return p, "", s.startOpenBao(ctx, dir)
	}
	keyInUse := slices.ContainsFunc(p.masterKeyTokens(), func(t masterKeyToken) bool { return t.value != "" })
	if !keyInUse {
		if err := s.checkTerminal(ctx); err != nil {
			return project{}, "", err
		}
		if keyInUse, err = s.databaseUsedMasterKey(ctx, dir); err != nil {
			return project{}, "", err
		}
	}
	p, err = s.turnOpenBaoOn(ctx, dir, p)
	if err != nil {
		return project{}, "", err
	}
	if err := s.openOpenBao(ctx, dir, keyInUse); err != nil {
		return project{}, "", err
	}
	settings, rootToken, err := s.missingSettings(ctx, dir, p, keyInUse)
	if err != nil || len(settings) == 0 {
		return p, rootToken, err
	}
	if err := s.switchToOpenBao(ctx, dir, settings); err != nil {
		return project{}, "", err
	}
	if p, err = s.readProject(ctx, dir); err != nil {
		return project{}, "", err
	}
	if p.checkMasterKey(dir) != nil {
		return project{}, "", fmt.Errorf("%s does not use the settings written to .env, so Kourou is not started: remove the MASTER_KEY variables from your shell and from compose.override.yaml, then rerun this command", dir)
	}
	return p, rootToken, nil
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

func profilesWithOpenBao(dir string) (profiles []string, added bool, err error) {
	env, err := os.ReadFile(filepath.Join(dir, envName))
	if err != nil {
		return nil, false, err
	}
	profiles = envProfiles(env)
	if slices.Contains(profiles, openBaoProfile) {
		return profiles, false, nil
	}
	return append(profiles, openBaoProfile), true, nil
}

func (s session) turnOpenBaoOn(ctx context.Context, dir string, p project) (project, error) {
	profiles, added, err := profilesWithOpenBao(dir)
	if err != nil || !added {
		return p, err
	}
	if err := writeSettings(dir, profilesKey+"="+strings.Join(profiles, ",")); err != nil {
		return project{}, err
	}
	return s.readProject(ctx, dir)
}

func (s session) databaseUsedMasterKey(ctx context.Context, dir string) (bool, error) {
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "up", "-d", "--wait", "postgres"); err != nil {
		return false, fmt.Errorf("start the database: %w", err)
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

func (s session) missingSettings(ctx context.Context, dir string, p project, keyInUse bool) ([]string, string, error) {
	var settings []string
	if !p.hasKeyService() {
		settings = openBaoSettings
	}
	refused, err := s.refusedTokens(ctx, dir, p.masterKeyTokens())
	if err != nil || len(refused) == 0 {
		return settings, "", err
	}
	rootToken, err := s.readRootToken(ctx, setUpRootAsk)
	if err != nil && ctx.Err() == nil && len(refused) == 1 && refused[0].name == backupTokenKey {
		_, err = fmt.Fprintf(s.stderr, keptBackupToken, err, dir)
		return settings, "", err
	}
	if err != nil {
		return nil, "", err
	}
	created, err := s.createTokens(ctx, dir, rootToken, keyInUse, refused)
	if err != nil {
		return nil, "", err
	}
	if keyInUse {
		if err := s.dockerCompose(ctx, dir, nil, io.Discard, postgresExec("psql", "-v", "ON_ERROR_STOP=1", "-c", forgetGrants)...); err != nil {
			return nil, "", fmt.Errorf("have the migration write the policies of the tokens again: %w", err)
		}
	}
	return slices.Concat(settings, created), rootToken, nil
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
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, append([]string{"stop"}, masterKeyServices...)...); err != nil {
		return fmt.Errorf("stop Kourou before it uses its new settings: %w", err)
	}
	if err := writeSettings(dir, settings...); err != nil {
		return fmt.Errorf("%w: Kourou is stopped, rerun this command to finish", err)
	}
	return nil
}
