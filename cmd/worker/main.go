package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/neblens/kourou/domain/job"
	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/driver/postgres"
	"github.com/neblens/kourou/driver/runner/docker"
	"github.com/neblens/kourou/driver/runner/local"
	"github.com/neblens/kourou/driver/storage"
	"github.com/neblens/kourou/driver/storage/s3"
)

const (
	defaultSocket       = "/var/run/docker.sock"
	defaultCheckImage   = "kourou-check"
	defaultCheckScript  = "runners/check/check.py"
	defaultExportImage  = "kourou-export-onnxruntime"
	defaultExportScript = "runners/export/kourou_export/onnx_runtime.py"
	defaultVolume       = "kourou-jobs"
	jobInterval         = 5 * time.Second
)

func main() {
	if err := run(); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	jobs := jobsDir()
	if err := os.MkdirAll(jobs, 0o755); err != nil {
		return fmt.Errorf("create jobs directory: %w", err)
	}
	checker, exporter, err := runners()
	if err != nil {
		return err
	}
	db, err := postgres.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	pending, err := db.Pending(ctx)
	if err != nil {
		return err
	}
	if pending {
		return errors.New("migrations are pending: run migrate first")
	}
	store, err := storage.Open(ctx, storage.Config{
		Driver: os.Getenv("STORAGE_DRIVER"),
		S3: s3.Config{
			Endpoint:        os.Getenv("S3_ENDPOINT"),
			Region:          os.Getenv("S3_REGION"),
			Bucket:          os.Getenv("S3_BUCKET"),
			AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
		},
		Dir: os.Getenv("STORAGE_DIR"),
	})
	if err != nil {
		return err
	}
	// shortcut: one check and one export at a time per process, scale by running more workers until a queue backs up.
	var wg sync.WaitGroup
	wg.Go(func() {
		job.Run(ctx, db.Jobs(), jobInterval, model.CheckLease, map[string]job.Handler{
			model.KindCheckModel: model.CheckModel(db.Models(), store, checker, jobs),
		})
	})
	wg.Go(func() {
		job.Run(ctx, db.Jobs(), jobInterval, model.ExportLease, map[string]job.Handler{
			model.KindExportModel: model.ExportModel(db.Models(), store, exporter, jobs),
		})
	})
	wg.Wait()
	return nil
}

func runners() (check, export model.RunnerBackend, err error) {
	check, err = runnerBackend(cmp.Or(os.Getenv("CHECK_IMAGE"), defaultCheckImage), cmp.Or(os.Getenv("CHECK_SCRIPT"), defaultCheckScript))
	if err != nil {
		return nil, nil, err
	}
	export, err = runnerBackend(cmp.Or(os.Getenv("EXPORT_IMAGE"), defaultExportImage), cmp.Or(os.Getenv("EXPORT_SCRIPT"), defaultExportScript))
	return check, export, err
}

func runnerBackend(image, script string) (model.RunnerBackend, error) {
	switch backend := cmp.Or(os.Getenv("RUNNER_BACKEND"), "docker"); backend {
	case "docker":
		volume := cmp.Or(os.Getenv("JOBS_VOLUME"), defaultVolume)
		slog.Info("worker running models in Docker", "image", image, "jobs_dir", jobsDir(), "jobs_volume", volume)
		return docker.New(cmp.Or(os.Getenv("DOCKER_SOCKET"), defaultSocket), image, volume), nil
	case "local":
		slog.Warn("worker running models with the local runner backend: runners are not isolated, use it for development only", "script", script, "jobs_dir", jobsDir())
		return local.New(script, jobsDir()), nil
	default:
		return nil, fmt.Errorf("RUNNER_BACKEND %q is unknown: use docker or local", backend)
	}
}

func jobsDir() string {
	return cmp.Or(os.Getenv("JOBS_DIR"), filepath.Join(os.TempDir(), "kourou-jobs"))
}
