package cmdline

import (
	"errors"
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

func OpenProfile(home, app, name string) (string, string, error) {
	home, err := ProfilesHome(home, app)
	if err != nil {
		return "", "", err
	}
	if name == "" {
		target, err := os.ReadFile(filepath.Join(home, defaultProfile))
		if err != nil {
			return "", "", fmt.Errorf("no default profile, run profiles use <name> or pass --profile: %w", err)
		}
		name = strings.TrimSpace(string(target))
	}
	if err := ProfileName(name); err != nil {
		return "", "", err
	}
	dir := filepath.Join(home, name)
	url, err := ReadProfileFile(dir, ProfileURL)
	return dir, url, err
}

func ReadProfileFile(dir, file string) (string, error) {
	value, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return "", fmt.Errorf("profile %q: %w", filepath.Base(dir), err)
	}
	return strings.TrimSpace(string(value)), nil
}

func AddProfile(home, app, name string, files ...NewFile) error {
	home, err := ProfilesHome(home, app)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	dir := filepath.Join(home, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	joined := make([]NewFile, len(files))
	for i, f := range files {
		f.Path = filepath.Join(dir, f.Path)
		joined[i] = f
	}
	if err := WriteAllNew(joined...); err != nil {
		return errors.Join(err, os.Remove(dir))
	}
	return nil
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
