package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/kourou"
)

const profileKey = "key"

func openProfile(home, name string, chunkSize int64) (*kourou.Client, error) {
	dir, url, err := cmdline.OpenProfile(home, app, name)
	if err != nil {
		return nil, err
	}
	key, err := cmdline.ReadProfileFile(dir, profileKey)
	if err != nil {
		return nil, err
	}
	client, err := kourou.New(kourou.Config{URL: url, Key: key, ChunkSize: chunkSize})
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", filepath.Base(dir), err)
	}
	return client, nil
}

func addProfile(ctx context.Context, s session, args []string) error {
	name, url := args[0], args[1]
	if err := cmdline.ProfileName(name); err != nil {
		return err
	}
	if f, ok := s.stdin.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("pipe the key into stdin, as in: kourou profiles add <name> <url> < key-file")
		}
	}
	key, err := cmdline.ReadLine(ctx, s.stdin)
	if err != nil {
		return fmt.Errorf("read the key from stdin: %w", err)
	}
	if _, err := kourou.New(kourou.Config{URL: url, Key: key}); err != nil {
		return err
	}
	return cmdline.AddProfile(s.home, app, name,
		cmdline.NewFile{Path: cmdline.ProfileURL, Data: []byte(url + "\n"), Private: true},
		cmdline.NewFile{Path: profileKey, Data: []byte(key + "\n"), Private: true},
	)
}

func useProfile(_ context.Context, s session, args []string) error {
	return cmdline.UseProfile(s.home, app, args[0])
}
