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

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	dumpName  = "kourou.dump"
	dumpTemp  = ".kourou-*.dump"
	stdStream = "-"
	sudoHint  = "run kouadm with sudo, since the images' user owns secrets and storage"
)

func backupCommand(s *session) *cobra.Command {
	return leaf(s, "backup <dir> <archive|->", "Archive the database and the folder of a project from compose init into a tar file, or stdout for -, with the services API stopped meanwhile", backupCompose, cmdline.ExactArgs("dir", "archive"))
}

func backupCompose(ctx context.Context, s session, args []string) error {
	dir, target := args[0], args[1]
	if err := checkInstall(dir); err != nil {
		return err
	}
	if err := s.dockerCompose(ctx, dir, nil, s.stderr, createRolesRun...); err != nil {
		return fmt.Errorf("check the install's release restores its roles: %w: update the install with kouadm compose update first", err)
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
	err := s.dockerCompose(ctx, dir, nil, s.stderr, "stop", "api")
	if err != nil {
		err = fmt.Errorf("stop the services API: %w", err)
	} else {
		// shortcut: the services API stays stopped while storage is archived, pin its files with hard links during the stop once that window hurts.
		err = writeArchive(ctx, s, dir, out)
	}
	err = finish(err)
	if startErr := s.dockerCompose(context.WithoutCancel(ctx), dir, nil, s.stderr, "start", "api"); startErr != nil {
		err = errors.Join(err, fmt.Errorf("start the services API again: %w", startErr))
	}
	return err
}

func writeArchive(ctx context.Context, s session, dir string, out io.Writer) (err error) {
	dump, err := os.CreateTemp(dir, dumpTemp)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dump.Close(), os.Remove(dump.Name())) }()
	if err := s.dockerCompose(ctx, dir, nil, dump, postgresExec("pg_dump", "-Fc")...); err != nil {
		return fmt.Errorf("dump the database: %w", err)
	}
	dumpInfo, err := dump.Stat()
	if err != nil {
		return err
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
	if _, err := dump.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := writeEntry(archive, dumpName, dumpInfo, dump); err != nil {
		return err
	}
	return archive.Close()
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
	if temp, _ := filepath.Match(dumpTemp, name); temp || name == dumpName {
		return nil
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
