package cli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/client/internal/cmdline"
)

const (
	clientCert = "client.pem"
	clientKey  = "client.key"
)

func openProfile(home, name string) (*admin.Client, error) {
	dir, url, err := cmdline.OpenProfile(home, app, name)
	if err != nil {
		return nil, err
	}
	client, err := admin.New(admin.Config{
		URL:      url,
		CertFile: filepath.Join(dir, clientCert),
		KeyFile:  filepath.Join(dir, clientKey),
		CAFile:   filepath.Join(dir, caCert),
	})
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", filepath.Base(dir), err)
	}
	return client, nil
}

func useProfile(_ context.Context, s session, args []string) error {
	return cmdline.UseProfile(s.home, app, args[0])
}
