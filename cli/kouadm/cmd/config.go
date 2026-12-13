package cmd

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/admin"
)

const (
	clientCert = "client.pem"
	clientKey  = "client.key"
)

func openProfile(s session) (*admin.Client, error) {
	dir, url, err := cmdline.OpenProfile(s.home, app, s.profile)
	if err != nil {
		return nil, err
	}
	client, err := admin.New(admin.Config{
		URL:      url,
		CertFile: filepath.Join(dir, clientCert),
		KeyFile:  filepath.Join(dir, clientKey),
		CAFile:   filepath.Join(dir, caCert),
		Warn:     func(msg string) { _, _ = fmt.Fprintf(s.stderr, "warning: %s\n", msg) },
	})
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", filepath.Base(dir), err)
	}
	return client, nil
}

func useProfile(_ context.Context, s session, args []string) error {
	return cmdline.UseProfile(s.home, app, args[0])
}
