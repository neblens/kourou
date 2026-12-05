package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/neblens/kourou/core/domain/job"
)

const (
	KindCheckModel = "check-model"
	CheckPending   = "pending"
	CheckAccepted  = "accepted"
	CheckRefused   = "refused"
	CheckLease     = downloadTime + checkTime + 5*time.Minute

	downloadTime  = 30 * time.Minute
	checkTime     = 10 * time.Minute
	invalidResult = "the check produced an invalid result"
	verdictFile   = "verdict.json"
)

var checkLimits = Limits{CPUs: 1, Memory: 512 << 20, Pids: 32}

type CheckRequest struct {
	VersionID string `json:"version_id"`
}

func CheckModel(repo Repository, storage Storage, runner RunnerBackend, jobs string) job.Handler {
	return func(ctx context.Context, j job.Job) error {
		var req CheckRequest
		if err := json.Unmarshal(j.Payload, &req); err != nil {
			return fmt.Errorf("decode version to check: %w", err)
		}
		v, err := repo.VersionToCheck(ctx, j.OrganisationID, req.VersionID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		c, err := check(ctx, storage, runner, jobs, j.ID, objectKey(j.OrganisationID, v.ID, FileArchive, v.Object))
		if err != nil {
			return err
		}
		return repo.RecordCheck(ctx, v.ID, c)
	}
}

func check(ctx context.Context, storage Storage, runner RunnerBackend, jobs, id, key string) (Check, error) {
	root, err := os.OpenRoot(jobs)
	if err != nil {
		return Check{}, fmt.Errorf("open jobs directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	defer func() {
		if err := removeJob(root, id); err != nil {
			slog.Error("remove job directory", "job", id, "error", err)
		}
	}()
	downloadCtx, cancelDownload := context.WithTimeout(ctx, downloadTime)
	defer cancelDownload()
	if err := prepare(downloadCtx, root, storage, id, key); err != nil {
		return Check{}, err
	}
	failure, err := runJob(ctx, runner, "check stopped", id, checkTime, checkLimits)
	if err != nil {
		return Check{}, err
	}
	if failure != "" {
		return refused(failure), nil
	}
	return readVerdict(ctx, root, id)
}

func prepare(ctx context.Context, root *os.Root, storage Storage, id, key string) error {
	in, out := filepath.Join(id, "in"), filepath.Join(id, "out")
	if err := removeJob(root, id); err != nil {
		return fmt.Errorf("remove leftover job directory: %w", err)
	}
	if err := root.MkdirAll(in, 0o755); err != nil {
		return fmt.Errorf("create job input directory: %w", err)
	}
	if err := root.Mkdir(out, 0o777); err != nil {
		return fmt.Errorf("create job output directory: %w", err)
	}
	if err := openToRunner(root, map[string]os.FileMode{in: 0o755, out: 0o777}); err != nil {
		return err
	}
	archive, err := storage.Get(ctx, key)
	if err != nil {
		return err
	}
	defer func() {
		if err := archive.Close(); err != nil {
			slog.Error("close archive", "key", key, "error", err)
		}
	}()
	file, err := root.OpenFile(filepath.Join(in, "archive"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("create job archive: %w", err)
	}
	if _, err := io.Copy(file, archive); err != nil {
		_ = file.Close()
		return fmt.Errorf("download archive: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("write job archive: %w", err)
	}
	return openToRunner(root, map[string]os.FileMode{filepath.Join(in, "archive"): 0o644})
}

func removeJob(root *os.Root, id string) error {
	err := fs.WalkDir(root.FS(), id, func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		return root.Chmod(name, 0o700)
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return errors.Join(err, root.RemoveAll(id))
}

func openToRunner(root *os.Root, modes map[string]os.FileMode) error {
	for name, mode := range modes {
		if err := root.Chmod(name, mode); err != nil {
			return fmt.Errorf("open %s to the runner: %w", name, err)
		}
	}
	return nil
}

func readVerdict(ctx context.Context, root *os.Root, id string) (Check, error) {
	out, err := root.OpenRoot(filepath.Join(id, "out"))
	if err != nil {
		return refused(invalidResult), nil
	}
	defer func() { _ = out.Close() }()
	v, err := readOutcome(ctx, out, verdictFile, CheckAccepted, CheckRefused, invalidResult)
	return Check(v), err
}

func refused(reason string) Check {
	return Check{State: CheckRefused, Reason: truncateReason(reason)}
}
