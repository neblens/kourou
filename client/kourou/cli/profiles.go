package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/neblens/kourou/client/internal/cmdline"
	"github.com/neblens/kourou/client/kourou"
)

const profileKey = "key"

func openProfile(home, name string) (*kourou.Client, error) {
	name, err := cmdline.ResolveProfile(home, name)
	if err != nil {
		return nil, err
	}
	var values [2]string
	for i, file := range []string{cmdline.ProfileURL, profileKey} {
		value, err := os.ReadFile(filepath.Join(home, name, file))
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", name, err)
		}
		values[i] = strings.TrimSpace(string(value))
	}
	client, err := kourou.New(kourou.Config{URL: values[0], Key: values[1]})
	if err != nil {
		return nil, fmt.Errorf("profile %q: %w", name, err)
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
	home, err := cmdline.ProfilesHome(s.home, app)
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
	err = cmdline.WriteAllNew(
		cmdline.NewFile{Path: filepath.Join(dir, cmdline.ProfileURL), Data: []byte(url + "\n"), Private: true},
		cmdline.NewFile{Path: filepath.Join(dir, profileKey), Data: []byte(key + "\n"), Private: true},
	)
	if err != nil {
		return errors.Join(err, os.Remove(dir))
	}
	return nil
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
