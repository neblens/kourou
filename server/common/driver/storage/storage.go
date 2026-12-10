package storage

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage/fs"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
)

type Config struct {
	Driver string
	S3     s3.Config
	Dir    string
	Logs   log.LoggerProvider
}

func Open(ctx context.Context, cfg Config) (model.Storage, error) {
	switch cfg.Driver {
	case "", "s3":
		bucket := s3.New(cfg.S3)
		if err := bucket.EnsureBucket(ctx); err != nil {
			return nil, err
		}
		return bucket, nil
	case "fs":
		dir, err := fs.Open(ctx, cfg.Logs, cfg.Dir)
		if err != nil {
			return nil, err
		}
		return dir, nil
	default:
		return nil, fmt.Errorf("STORAGE_DRIVER %q is unknown: use s3 or fs", cfg.Driver)
	}
}
