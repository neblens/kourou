package cmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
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
	openBaoProfile     = "openbao"
	profilesKey        = "COMPOSE_PROFILES"
	openBaoGuide       = "the guide Recover the OpenBao of a Compose install"
	externalKeyGuide   = "follow the guide Encrypt builds and subscription secrets at rest"
	readBaoToken       = `read -r BAO_TOKEN && export BAO_TOKEN && `
	writeBaoPolicy     = `bao policy write "$0" - >/dev/null && `
	createMigrateToken = readBaoToken + writeBaoPolicy + `bao token create -policy="$0" -ttl=15m -explicit-max-ttl=15m -field=token`
)

var (
	masterKeyServices = []string{"api", "devices", "admin"}
	openBaoSettings   = slices.Concat(masterKeySettings("API"), masterKeySettings("DEVICES"), masterKeySettings("ADMIN"))
)

func masterKeySettings(process string) []string {
	return []string{
		process + "_MASTER_KEY_DRIVER=transit",
		process + "_MASTER_KEY_URL=" + openBaoOrigin + "/v1/" + openBaoMount,
		process + "_MASTER_KEY_NAME=" + openBaoKey,
	}
}

type openBaoState struct{ Initialized, Sealed bool }

func envProfiles(env []byte) []string {
	return strings.FieldsFunc(strings.ReplaceAll(envValue(env, profilesKey), " ", ""), func(r rune) bool { return r == ',' })
}

func setUpOpenBao(dir string) string {
	return "run kouadm compose up " + dir
}

func (p project) runsOpenBao() bool {
	_, inProject := p.Services[openBaoService]
	return p.namesOpenBao() && inProject
}

func (p project) namesOpenBao() bool {
	env := p.Services["api"].Environment
	address, err := url.Parse(env["API_MASTER_KEY_URL"])
	return err == nil && env["API_MASTER_KEY_DRIVER"] == "transit" && address.Hostname() == openBaoService
}

func (p project) hasKeyService() bool {
	return setsKeyService(func(service, variable string) string { return p.Services[service].Environment[variable] })
}

func (p project) usesOwnKeyService() bool {
	return p.hasKeyService() && !p.namesOpenBao()
}

func setsKeyService(value func(service, variable string) string) bool {
	return slices.ContainsFunc(masterKeyServices, func(name string) bool {
		prefix := strings.ToUpper(name) + "_MASTER_KEY_"
		return value(name, prefix+"DRIVER") != "" || value(name, prefix+"URL") != ""
	})
}

func (p project) unsetKeySettings() []string {
	var unset []string
	for _, name := range masterKeyServices {
		for _, setting := range []string{"DRIVER", "URL", "NAME", "TOKEN"} {
			variable := strings.ToUpper(name) + "_MASTER_KEY_" + setting
			if value, passed := p.Services[name].Environment[variable]; passed && value == "" {
				unset = append(unset, variable)
			}
		}
	}
	return unset
}

func (s session) shipsOpenBao(ctx context.Context, dir string, p project) (bool, error) {
	if p.runsOpenBao() {
		return true, nil
	}
	profiles, _, err := profilesWithOpenBao(dir)
	if err != nil {
		return false, err
	}
	var flags []string
	for _, profile := range profiles {
		flags = append(flags, "--profile", profile)
	}
	profiled, err := s.readProject(ctx, dir, flags...)
	_, ships := profiled.Services[openBaoService]
	return ships, err
}

func (p project) checkMasterKey(dir string) error {
	for _, setting := range openBaoSettings {
		name, want, _ := strings.Cut(setting, "=")
		got := cmp.Or(p.Services["api"].Environment[name], p.Services["devices"].Environment[name], p.Services["admin"].Environment[name])
		if got != want {
			return fmt.Errorf("%s sets %s to another master key than the one kouadm manages: %s", dir, name, externalKeyGuide)
		}
	}
	return nil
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
