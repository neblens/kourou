package cmd

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
)

func uploadBuild(ctx context.Context, s session, args []string) error {
	modelID, versionID, file := args[0], args[1], args[3]
	b := kourou.NewBuild{Runtime: args[2], Quantization: s.quantization, UploadLifetime: s.uploadLifetime}
	return s.sendFile(file, modelID, versionID, func(f *os.File, size int64) (model.Build, error) {
		return s.client.UploadBuild(ctx, modelID, versionID, b, f, size)
	})
}

func parseLifetime(s *session) func(string) error {
	return func(flag string) error {
		d, err := time.ParseDuration(flag)
		if err != nil {
			return err
		}
		if d < time.Second {
			return errors.New("want at least 1s")
		}
		s.uploadLifetime = d
		return nil
	}
}

func parseChunkSize(s *session) func(string) error {
	return func(flag string) (err error) {
		if s.chunkSize, err = cmdline.ParseSize(flag); err != nil {
			return err
		}
		return kourou.CheckChunkSize(s.chunkSize)
	}
}

func chunkSizeHelp() string {
	return fmt.Sprintf("The size of the chunks sent, one of %s, %s if unset", kourou.ChunkSizeChoices(), cmdline.FormatSize(kourou.DefaultChunkSize))
}

func resumeBuild(ctx context.Context, s session, args []string) error {
	modelID, versionID, buildID, file := args[0], args[1], args[2], args[3]
	return s.sendFile(file, modelID, versionID, func(f *os.File, size int64) (model.Build, error) {
		return s.client.ResumeUpload(ctx, modelID, versionID, buildID, f, size)
	})
}

func (s session) sendFile(path, modelID, versionID string, send func(*os.File, int64) (model.Build, error)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	b, err := send(f, info.Size())
	if cut, ok := errors.AsType[*kourou.UploadError](err); ok && cut.BuildID != "" && !gone(err) {
		command := []string{app}
		if s.profile != "" {
			command = append(command, "--profile", s.profile)
		}
		_, _ = fmt.Fprintf(s.stderr, "Resume with: %s\nCancel with: %s\n",
			shellJoin(append(command, "builds", "resume", modelID, versionID, cut.BuildID, argPath(path))),
			shellJoin(append(command, "builds", "cancel", modelID, versionID, cut.BuildID)))
	}
	if err != nil {
		return err
	}
	return s.show(b, func() error { return writeBuilds(s.stdout, b) })
}

func gone(err error) bool {
	refused, ok := errors.AsType[*kourou.Error](err)
	return ok && (refused.Status == http.StatusNotFound || refused.Status == http.StatusGone)
}

func argPath(path string) string {
	if strings.HasPrefix(path, "-") {
		return "./" + path
	}
	return path
}

func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = arg
		if strings.Trim(arg, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=@%+,") != "" {
			quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
	}
	return strings.Join(quoted, " ")
}

func uploadStatus(ctx context.Context, s session, args []string) error {
	status, err := s.client.UploadState(ctx, args[0], args[1], args[2])
	if err != nil {
		return err
	}
	return s.show(status, func() error { return writeUploadStatus(s.stdout, status) })
}

func cancelUpload(ctx context.Context, s session, args []string) error {
	return s.client.CancelUpload(ctx, args[0], args[1], args[2])
}

func deleteBuild(ctx context.Context, s session, args []string) error {
	return s.client.DeleteBuild(ctx, args[0], args[1], args[2])
}

func download(ctx context.Context, s session, args []string) error {
	if args[3] != "-" {
		if _, err := os.Lstat(args[3]); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s: %w", args[3], cmp.Or(err, fs.ErrExist))
		}
	}
	file, err := s.client.Download(ctx, args[0], args[1], args[2])
	if err != nil {
		return err
	}
	defer func() { _ = file.Body.Close() }()
	if args[3] == "-" {
		_, err = io.Copy(s.stdout, file.Body)
		return err
	}
	return save(args[3], file.Body)
}

func save(path string, body io.Reader) error {
	tmp, err := os.OpenFile(filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+rand.Text()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, body)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Link(tmp.Name(), path)
	}
	return errors.Join(err, os.Remove(tmp.Name()))
}

func downloadLink(ctx context.Context, s session, args []string) error {
	link, err := s.client.DownloadLink(ctx, args[0], args[1], args[2], s.linkLifetime)
	if err != nil {
		return err
	}
	return s.show(link, func() error { return writeLink(s.stdout, link) })
}
