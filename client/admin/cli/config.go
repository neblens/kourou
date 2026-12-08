package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/client/internal/cmdline"
)

const (
	clientCert = "client.pem"
	clientKey  = "client.key"
)

func openProfile(home, name string) (*admin.Client, error) {
	name, err := cmdline.ResolveProfile(home, name)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, name)
	url, err := os.ReadFile(filepath.Join(dir, cmdline.ProfileURL))
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", name, err)
	}
	client, err := admin.New(admin.Config{
		URL:      strings.TrimSpace(string(url)),
		CertFile: filepath.Join(dir, clientCert),
		KeyFile:  filepath.Join(dir, clientKey),
		CAFile:   filepath.Join(dir, caCert),
	})
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", name, err)
	}
	return client, nil
}

func useProfile(_ context.Context, s session, args []string) error {
	return cmdline.UseProfile(s.home, app, args[0])
}
