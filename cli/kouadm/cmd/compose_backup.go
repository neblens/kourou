package cmd

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	dumpName        = "kourou.dump"
	dumpTemp        = ".kourou-*.dump"
	openBaoCopyName = "kourou-openbao.snap"
	openBaoCopyTemp = ".kourou-*.snap"
	saveOpenBao     = readBaoToken + `copy=$(mktemp) && trap 'rm -f "$copy"' EXIT && bao operator raft snapshot save "$copy" >&2 && cat "$copy"`
	stdStream       = "-"
	sudoHint        = "run kouadm with sudo, since the images' user owns secrets and storage"
	stopAsk         = "The services API stops while the backup runs, so clients get no answer from it. Continue? [y/N] "
	plaintextNotice = "This install has no key service yet, so the archive holds its builds and subscription secrets in plaintext: keep it private.\n"
)

func backupCommand(s *session) *cobra.Command {
	command := leaf(s, "backup <dir> <archive|-> [--yes]", "Archive the database, the folder and the OpenBao of a project from compose init into a tar file, or stdout for -, with the services API stopped meanwhile unless the builds sit in a bucket, which the archive leaves out, as it does the bucket of every storage location and the OpenBao unseal key", backupCompose, cmdline.ExactArgs("dir", "archive"))
	command.Flags().BoolVar(&s.compose.yes, "yes", false, "Stop the services API without asking")
	return command
}

func backupCompose(ctx context.Context, s session, args []string) error {
	dir, target := args[0], args[1]
	if err := checkInstall(dir); err != nil {
		return err
	}
	bucket, err := storesInBucket(dir)
	if err != nil {
		return err
	}
	out, finish := s.stdout, func(err error) error { return err }
	if target != stdStream {
		file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		out, finish = file, func(err error) error {
			if err = errors.Join(err, file.Close()); err != nil {
				return errors.Join(err, os.Remove(target))
			}
			return nil
		}
	}
	if !bucket && !s.compose.yes {
		if err := confirmStop(ctx, s); err != nil {
			return finish(err)
		}
	}
	p, err := s.checkRestorable(ctx, dir)
	if err != nil {
		return finish(err)
	}
	if !bucket {
		// shortcut: the services API stays stopped while storage is archived, pin its files with hard links during the stop once that window hurts.
		if err = s.dockerCompose(ctx, dir, nil, s.stderr, "stop", "api"); err != nil {
			err = fmt.Errorf("stop the services API: %w", err)
		}
	}
	if err == nil {
		err = writeArchive(ctx, s, dir, p, out)
	}
	err = finish(err)
	if bucket {
		return err
	}
	if startErr := s.dockerCompose(context.WithoutCancel(ctx), dir, nil, s.stderr, "start", "api"); startErr != nil {
		err = errors.Join(err, fmt.Errorf("start the services API again: %w", startErr))
	}
	return err
}

func (s session) checkRestorable(ctx context.Context, dir string) (project, error) {
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, createRolesRun...); err != nil {
		return project{}, fmt.Errorf("check the install's release restores its roles: %w: update the install with kouadm compose update first", err)
	}
	p, err := s.readProject(ctx, dir)
	if err != nil {
		return project{}, err
	}
	if !p.hasKeyService() {
		if _, err := io.WriteString(s.stderr, plaintextNotice); err != nil {
			return project{}, err
		}
	}
	if p.runsOpenBao() {
		if _, err := s.renewOrExplain(ctx, dir, p.backupToken); err != nil {
			return project{}, err
		}
		if err := s.copyOpenBao(ctx, dir, p.backupToken.value, io.Discard); err != nil {
			return project{}, err
		}
	}
	return p, nil
}

func storesInBucket(dir string) (bool, error) {
	env, err := os.ReadFile(filepath.Join(dir, envName))
	if err != nil {
		return false, err
	}
	return envValue(env, "STORAGE_DRIVER") == "s3", nil
}

func envValue(env []byte, variable string) string {
	last := ""
	for line := range strings.Lines(string(env)) {
		name, value, ok := strings.Cut(line, "=")
		if ok && strings.TrimPrefix(strings.TrimSpace(name), "export ") == variable {
			value, _, _ = strings.Cut(value, " #")
			last = strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return last
}

func confirmStop(ctx context.Context, s session) error {
	if _, err := io.WriteString(s.stderr, stopAsk); err != nil {
		return err
	}
	answer, err := cmdline.ReadLine(ctx, s.stdin)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if answer = strings.ToLower(answer); answer != "y" && answer != "yes" {
		return errors.New("backup canceled: pass --yes to back up with the services API stopped")
	}
	return nil
}

func writeArchive(ctx context.Context, s session, dir string, p project, out io.Writer) (err error) {
	dump, err := os.CreateTemp(dir, dumpTemp)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dump.Close(), os.Remove(dump.Name())) }()
	if err := s.dockerCompose(ctx, dir, nil, dump, postgresExec("pg_dump", "-Fc")...); err != nil {
		return fmt.Errorf("dump the database: %w", err)
	}
	var self fs.FileInfo
	if file, ok := out.(*os.File); ok {
		if self, err = file.Stat(); err != nil {
			return err
		}
	}
	archive := tar.NewWriter(out)
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return addEntry(archive, dir, path, entry, self)
	}); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("%w: %s", err, sudoHint)
		}
		return err
	}
	if p.runsOpenBao() {
		if err := s.archiveOpenBao(ctx, dir, p.backupToken.value, archive); err != nil {
			return err
		}
	}
	if err := writeTempEntry(archive, dumpName, dump); err != nil {
		return err
	}
	return archive.Close()
}

func (s session) archiveOpenBao(ctx context.Context, dir string, token string, archive *tar.Writer) (err error) {
	saved, err := os.CreateTemp(dir, openBaoCopyTemp)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, saved.Close(), os.Remove(saved.Name())) }()
	if err := s.copyOpenBao(ctx, dir, token, saved); err != nil {
		return err
	}
	return writeTempEntry(archive, openBaoCopyName, saved)
}

func (s session) copyOpenBao(ctx context.Context, dir string, token string, out io.Writer) error {
	if err := s.dockerCompose(ctx, dir, strings.NewReader(token+"\n"), out, "exec", "-T", openBaoService, "sh", "-c", saveOpenBao); err != nil {
		return fmt.Errorf("copy OpenBao: %w", err)
	}
	return nil
}

func writeTempEntry(archive *tar.Writer, name string, temp *os.File) error {
	info, err := temp.Stat()
	if err != nil {
		return err
	}
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return writeEntry(archive, name, info, temp)
}

func addEntry(archive *tar.Writer, dir, path string, entry fs.DirEntry, self fs.FileInfo) error {
	name, err := filepath.Rel(dir, path)
	if err != nil {
		return err
	}
	info, err := entry.Info()
	if err != nil {
		return err
	}
	for _, own := range []string{dumpTemp, dumpName, openBaoCopyTemp, openBaoCopyName} {
		if matched, _ := filepath.Match(own, name); matched {
			return nil
		}
	}
	if self != nil && os.SameFile(info, self) {
		return nil
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return fmt.Errorf("archive %s: not a regular file or a directory, so give the backup the real folder and move the files into it", path)
	}
	if info.IsDir() {
		return writeEntry(archive, filepath.ToSlash(name)+"/", info, nil)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	return writeEntry(archive, filepath.ToSlash(name), info, file)
}

func writeEntry(archive *tar.Writer, name string, info fs.FileInfo, content io.Reader) error {
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name, header.Uname, header.Gname = name, "", ""
	if err := archive.WriteHeader(header); err != nil || content == nil {
		return err
	}
	_, err = io.Copy(archive, content)
	return err
}
