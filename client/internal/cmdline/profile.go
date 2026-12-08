package cmdline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultProfile = "_default"
	ProfileURL     = "url"
)

func ProfilesHome(home, app string) (string, error) {
	if home != "" {
		return home, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		userHome, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", fmt.Errorf("locate the profiles: %w", err)
		}
		dir = filepath.Join(userHome, ".config")
	}
	return filepath.Join(dir, app), nil
}

func ProfileName(name string) error {
	if name == defaultProfile || name == "." || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return fmt.Errorf("invalid profile name %q", name)
	}
	return nil
}

func ResolveProfile(home, name string) (string, error) {
	if name == "" {
		target, err := os.ReadFile(filepath.Join(home, defaultProfile))
		if err != nil {
			return "", fmt.Errorf("no default profile, run profiles use <name> or pass --profile: %w", err)
		}
		name = strings.TrimSpace(string(target))
	}
	return name, ProfileName(name)
}

func UseProfile(home, app, name string) error {
	if err := ProfileName(name); err != nil {
		return err
	}
	home, err := ProfilesHome(home, app)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(home, name, ProfileURL)); err != nil {
		return fmt.Errorf("profile %q: %w", name, err)
	}
	return os.WriteFile(filepath.Join(home, defaultProfile), []byte(name+"\n"), 0o600)
}
