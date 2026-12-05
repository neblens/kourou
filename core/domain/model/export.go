package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/job"
)

const (
	ExportLease = downloadTime + exportTime + uploadTime + 5*time.Minute

	exportTime    = 30 * time.Minute
	uploadTime    = 30 * time.Minute
	exportRuntime = "onnxruntime"
	invalidExport = "the export produced an invalid result"
	resultFile    = "result.json"
	builtFile     = "model.onnx"
	maxBuild      = 2 << 30
)

var exportLimits = Limits{CPUs: 2, Memory: 4 << 30, Pids: 256}

type buildInput struct {
	BuildID       string `json:"build_id"`
	VersionID     string `json:"version_id"`
	VersionSHA256 string `json:"version_sha256"`
}

func ExportModel(repo Repository, storage Storage, runner RunnerBackend, jobs string) job.Handler {
	return func(ctx context.Context, j job.Job) error {
		var req ExportRequest
		if err := json.Unmarshal(j.Payload, &req); err != nil {
			return fmt.Errorf("decode build to export: %w", err)
		}
		b, v, err := repo.BuildToExport(ctx, j.OrganisationID, req.BuildID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		built := failedBuild(fmt.Sprintf("runtime %s in %s is not supported", b.Runtime, b.Quantization))
		if b.Runtime == exportRuntime && b.Quantization == defaultQuantization {
			if built, err = export(ctx, storage, runner, jobs, j, b, v); err != nil {
				return err
			}
		}
		// shortcut: a hard kill between the store and the record leaves one orphan object, sweep build objects with no row once that cost shows.
		err = repo.RecordBuild(ctx, j.OrganisationID, b.ID, built)
		if err != nil && built.Object != "" {
			key := objectKey(j.OrganisationID, v.ID, FileBuild, built.Object)
			if err := storage.Delete(context.WithoutCancel(ctx), key); err != nil {
				slog.Error("delete unrecorded build", "key", key, "error", err)
			}
		}
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
}

func export(ctx context.Context, storage Storage, runner RunnerBackend, jobs string, j job.Job, b Build, v Version) (Build, error) {
	root, err := os.OpenRoot(jobs)
	if err != nil {
		return Build{}, fmt.Errorf("open jobs directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	defer func() {
		if err := removeJob(root, j.ID); err != nil {
			slog.Error("remove job directory", "job", j.ID, "error", err)
		}
	}()
	downloadCtx, cancelDownload := context.WithTimeout(ctx, downloadTime)
	defer cancelDownload()
	if err := prepare(downloadCtx, root, storage, j.ID, objectKey(j.OrganisationID, v.ID, FileArchive, v.Object)); err != nil {
		return Build{}, err
	}
	if err := writeBuildInput(ctx, root, j.ID, buildInput{BuildID: b.ID, VersionID: v.ID, VersionSHA256: v.SHA256}); err != nil {
		return Build{}, err
	}
	failure, err := runJob(ctx, runner, "export stopped", j.ID, exportTime, exportLimits)
	if err != nil {
		return Build{}, err
	}
	if failure != "" {
		return failedBuild(failure), nil
	}
	out, err := root.OpenRoot(filepath.Join(j.ID, "out"))
	if err != nil {
		return failedBuild(invalidExport), nil
	}
	defer func() { _ = out.Close() }()
	result, err := readOutcome(ctx, out, resultFile, BuildReady, BuildFailed, invalidExport)
	if err != nil {
		return Build{}, err
	}
	if result.State == BuildFailed {
		return failedBuild(result.Reason), nil
	}
	uploadCtx, cancelUpload := context.WithTimeout(ctx, uploadTime)
	defer cancelUpload()
	return storeBuild(uploadCtx, storage, out, j.OrganisationID, v.ID)
}

func writeBuildInput(ctx context.Context, root *os.Root, id string, in buildInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode build input: %w", err)
	}
	name := filepath.Join(id, "in", "build.json")
	if err := root.WriteFile(name, data, 0o644); err != nil {
		return fmt.Errorf("write build input: %w", err)
	}
	return openToRunner(root, map[string]os.FileMode{name: 0o644})
}

func storeBuild(ctx context.Context, storage Storage, out *os.Root, organisationID, versionID string) (Build, error) {
	info, err := out.Lstat(builtFile)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxBuild {
		return failedBuild(invalidExport), nil
	}
	file, err := out.Open(builtFile)
	if err != nil {
		return failedBuild(invalidExport), nil
	}
	defer func() { _ = file.Close() }()
	b := Build{State: BuildReady, Size: info.Size(), Object: uuid.NewV7().String()}
	hash := sha256.New()
	if err := storage.Put(ctx, objectKey(organisationID, versionID, FileBuild, b.Object), io.TeeReader(io.LimitReader(file, b.Size), hash), b.Size); err != nil {
		return Build{}, err
	}
	b.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return b, nil
}

func failedBuild(reason string) Build {
	return Build{State: BuildFailed, FailureReason: truncateReason(reason)}
}
