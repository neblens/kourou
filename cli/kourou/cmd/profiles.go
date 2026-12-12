package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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
	key, err := readLine(ctx, s.stdin)
	if err != nil {
		return err
	}
	if _, err := kourou.New(kourou.Config{URL: url, Key: key}); err != nil {
		return err
	}
	return cmdline.AddProfile(s.home, app, name,
		cmdline.NewFile{Path: cmdline.ProfileURL, Data: []byte(url + "\n"), Private: true},
		cmdline.NewFile{Path: profileKey, Data: []byte(key + "\n"), Private: true},
	)
}

func readLine(ctx context.Context, r io.Reader) (string, error) {
	type read struct {
		line string
		err  error
	}
	done := make(chan read, 1)
	go func() {
		line, err := bufio.NewReader(r).ReadString('\n')
		done <- read{line, err}
	}()
	select {
	case <-ctx.Done():
		if c, ok := r.(io.Closer); ok {
			return "", errors.Join(ctx.Err(), c.Close())
		}
		return "", ctx.Err()
	case got := <-done:
		if got.err != nil && got.line == "" {
			return "", fmt.Errorf("read the key from stdin: %w", got.err)
		}
		return strings.TrimSpace(got.line), nil
	}
}

func useProfile(_ context.Context, s session, args []string) error {
	return cmdline.UseProfile(s.home, app, args[0])
}
