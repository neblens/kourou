package cmd

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	postgresVolume = "kourou_postgres"
	openBaoVolume  = "kourou_bao"
	loadOpenBao    = `copy=$(mktemp) && trap 'rm -f "$copy"' EXIT && cat >"$copy" && keys=$(bao operator init -key-shares=1 -key-threshold=1) && bao operator unseal "$(echo "$keys" | sed -n "s/^Unseal Key 1: //p")" >/dev/null && BAO_TOKEN=$(echo "$keys" | sed -n "s/^Initial Root Token: //p") && export BAO_TOKEN && for _ in $(seq 60); do bao token lookup >/dev/null 2>&1 && break; sleep 1; done && bao operator raft snapshot restore -force "$copy"`
	restoredSteps  = `Compose project %[1]s restored and started.
Next:
  kouadm organizations list
`
)

var createRolesRun = []string{"run", "--rm", "migrate", "migrate", "roles"}

func restoreCommand(s *session) *cobra.Command {
	return leaf(s, "restore <dir> <archive|->", "Extract an archive from compose backup, or stdin for -, into a new <dir>, restore its database and its OpenBao, asking for the original unseal key, and start the install, on a host holding no other install", restoreCompose, cmdline.ExactArgs("dir", "archive"))
}

func restoreCompose(ctx context.Context, s session, args []string) error {
	dir, source := args[0], args[1]
	var volumes strings.Builder
	if err := s.run(ctx, nil, "docker", []string{"volume", "ls", "-q"}, nil, &volumes, s.stderr); err != nil {
		return fmt.Errorf("list the host's docker volumes: %w", err)
	}
	held := strings.Fields(volumes.String())
	if slices.Contains(held, postgresVolume) {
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
	p, saved, err := s.unpack(ctx, in, dir, held)
	if err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	if saved != nil {
		defer func() { _ = saved.Close() }()
	}
	if err := restoreDatabase(ctx, s, dir); err != nil {
		return err
	}
	if saved != nil {
		if err := s.restoreOpenBao(ctx, dir, p, saved); err != nil {
			return err
		}
	}
	if err := s.startProject(ctx, dir, p, ""); err != nil {
		return err
	}
	_, err = fmt.Fprintf(s.stdout, restoredSteps, dir)
	return err
}

func (s session) unpack(ctx context.Context, in io.Reader, dir string, held []string) (project, *os.File, error) {
	if err := extract(ctx, in, dir); err != nil {
		return project{}, nil, err
	}
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return project{}, nil, err
	}
	saved, err := s.takeOpenBaoCopy(ctx, dir, p, held)
	return p, saved, err
}

func (s session) takeOpenBaoCopy(ctx context.Context, dir string, p project, held []string) (*os.File, error) {
	path := filepath.Join(dir, openBaoCopyName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if !p.runsOpenBao() {
		return nil, errors.New("the archive holds a copy of OpenBao, but its .env and Compose files name no OpenBao to load it into")
	}
	if slices.Contains(held, openBaoVolume) {
		return nil, fmt.Errorf("this host already holds an OpenBao, the %[1]s volume, and the archive would replace it: if no install needs its keys, remove its container, run docker volume rm %[1]s, then restore again", openBaoVolume)
	}
	if err := s.stty(ctx, "echo"); err != nil {
		return nil, fmt.Errorf("the archive holds a copy of OpenBao, and restoring it asks for its unseal key: %w: %s, with the archive as a file", err, fromATerminal)
	}
	saved, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return saved, os.Remove(path)
}

func (s session) restoreOpenBao(ctx context.Context, dir string, p project, saved io.Reader) error {
	startOver := fmt.Sprintf("run docker compose down -v in %[1]s, delete %[1]s, then restore again", dir)
	state, err := s.runOpenBao(ctx, dir)
	if err == nil && state.Initialized {
		return fmt.Errorf("OpenBao already holds keys, so the archive's copy is not loaded and Kourou is not started: if no install needs those keys, %s", startOver)
	}
	if err == nil {
		err = s.dockerCompose(ctx, dir, saved, io.Discard, "exec", "-T", openBaoService, "sh", "-c", loadOpenBao)
	}
	if err != nil {
		return fmt.Errorf("load the archive's copy of OpenBao: %w: Kourou is not started: to start over, %s", err, startOver)
	}
	if err = s.dockerCompose(ctx, dir, nil, s.stderr, "restart", openBaoService); err == nil {
		err = s.startOpenBao(ctx, dir)
	}
	if err != nil {
		return fmt.Errorf("%s restored, but OpenBao is still locked: %w: to finish, %s", dir, err, setUpOpenBao(dir))
	}
	withoutUnsetAdmin := slices.DeleteFunc(p.masterKeyTokens(), func(t masterKeyToken) bool { return t.name == adminTokenKey && t.value == "" })
	if err := s.renewEach(ctx, dir, withoutUnsetAdmin); err != nil {
		return fmt.Errorf("%s restored, but Kourou is not started:\n%w", dir, err)
	}
	return nil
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
