package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/neblens/kourou/client/admin"
)

const defaultProfile = "_default"

func profilesHome(home string) (string, error) {
	if home != "" {
		return home, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate the profiles: %w", err)
	}
	return filepath.Join(dir, "kouadm"), nil
}

func profileName(name string) error {
	if name == defaultProfile || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return fmt.Errorf("invalid profile name %q", name)
	}
	return nil
}

func openProfile(home, name string) (*admin.Client, error) {
	if name == "" {
		target, err := os.ReadFile(filepath.Join(home, defaultProfile))
		if err != nil {
			return nil, fmt.Errorf("no default profile, run profiles use <name> or pass --profile: %w", err)
		}
		name = strings.TrimSpace(string(target))
	}
	if err := profileName(name); err != nil {
		return nil, err
	}
	dir := filepath.Join(home, name)
	url, err := os.ReadFile(filepath.Join(dir, "url"))
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", name, err)
	}
	client, err := admin.New(admin.Config{
		URL:      strings.TrimSpace(string(url)),
		CertFile: filepath.Join(dir, "client.pem"),
		KeyFile:  filepath.Join(dir, "client.key"),
		CAFile:   filepath.Join(dir, "ca.pem"),
	})
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", name, err)
	}
	return client, nil
}

func useProfile(_ context.Context, s session, args []string) error {
	name := args[0]
	if err := profileName(name); err != nil {
		return err
	}
	home, err := profilesHome(s.home)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(home, name, "url")); err != nil {
		return fmt.Errorf("profile %q: %w", name, err)
	}
	return os.WriteFile(filepath.Join(home, defaultProfile), []byte(name+"\n"), 0o600)
}
