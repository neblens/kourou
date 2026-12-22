package cmd

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	postgresVolume = "kourou_postgres"
	restoredSteps  = `Compose project %[1]s restored and started.
Next:
  kouadm organizations list
`
)

var createRolesRun = []string{"run", "--rm", "migrate", "migrate", "roles"}

func restoreCommand(s *session) *cobra.Command {
	return leaf(s, "restore <dir> <archive|->", "Extract an archive from compose backup, or stdin for -, into a new <dir>, restore its database and start the install, on a host holding no other install", restoreCompose, cmdline.ExactArgs("dir", "archive"))
}

func restoreCompose(ctx context.Context, s session, args []string) error {
	dir, source := args[0], args[1]
	var volumes strings.Builder
	if err := s.run(ctx, nil, "docker", []string{"volume", "ls", "-q", "--filter", "name=^" + postgresVolume + "$"}, nil, &volumes, s.stderr); err != nil {
		return fmt.Errorf("list the host's docker volumes: %w", err)
	}
	if strings.TrimSpace(volumes.String()) != "" {
		return fmt.Errorf("this host already holds an install's database, the %s volume: remove that install first", postgresVolume)
	}
	in := s.stdin
	if source != stdStream {
		file, err := os.Open(source)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		in = file
	}
	if err := os.Mkdir(dir, 0o755); errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%w: restore into a new directory", err)
	} else if err != nil {
		return err
	}
	if err := extract(ctx, in, dir); err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	if err := restoreDatabase(ctx, s, dir); err != nil {
		return err
	}
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, "up", "-d"); err != nil {
		return fmt.Errorf("start the install: %w", err)
	}
	_, err := fmt.Fprintf(s.stdout, restoredSteps, dir)
	return err
}

func restoreDatabase(ctx context.Context, s session, dir string) (err error) {
	dumpPath := filepath.Join(dir, dumpName)
	dump, err := os.Open(dumpPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dump.Close(), os.Remove(dumpPath)) }()
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, createRolesRun...); err != nil {
		return fmt.Errorf("create the process roles: %w", err)
	}
	if err := s.dockerCompose(ctx, dir, dump, s.stderr, postgresExec("pg_restore", "--exit-on-error")...); err != nil {
		return fmt.Errorf("restore the database: %w", err)
	}
	return nil
}

func extract(ctx context.Context, in io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	archive := tar.NewReader(in)
	complete := false
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			if !complete {
				return fmt.Errorf("the archive ends before %s, so it is truncated or not from compose backup", dumpName)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the archive: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := extractEntry(root, archive, header); err != nil {
			return fmt.Errorf("%s: %w", header.Name, err)
		}
		complete = header.Name == dumpName
	}
}

func extractEntry(root *os.Root, archive io.Reader, header *tar.Header) error {
	name := filepath.FromSlash(strings.TrimSuffix(header.Name, "/"))
	if !filepath.IsLocal(name) {
		return errors.New("outside the project")
	}
	switch header.Typeflag {
	case tar.TypeDir:
		if name != "." {
			if err := root.Mkdir(name, 0o700); err != nil {
				return err
			}
		}
	case tar.TypeReg:
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(file, archive)
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
	default:
		return errors.New("not a regular file or a directory")
	}
	if header.Uid != os.Getuid() || header.Gid != os.Getgid() {
		if err := root.Lchown(name, header.Uid, header.Gid); err != nil {
			return fmt.Errorf("%w: %s", err, sudoHint)
		}
	}
	return root.Chmod(name, header.FileInfo().Mode().Perm())
}
