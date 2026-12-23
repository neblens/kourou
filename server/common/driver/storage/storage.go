package storage

import (
	"cmp"
	"context"
	"fmt"

	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/location"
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

func (cfg Config) Region() string {
	if cfg.Driver == "fs" {
		return ""
	}
	return cmp.Or(cfg.S3.Region, location.DefaultRegion)
}

func Open(ctx context.Context, cfg Config) (model.Storage, error) {
	switch cfg.Driver {
	case "", "s3":
		bucket := s3.New(cfg.S3)
		if err := bucket.CheckBucket(ctx); err != nil {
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
		return nil, fmt.Errorf("storage driver %q is unknown: use s3 or fs", cfg.Driver)
	}
}

func NewCheck(cfg Config) func(context.Context) error {
	switch cfg.Driver {
	case "", "s3":
		return s3.New(cfg.S3).CheckBucket
	case "fs":
		return func(ctx context.Context) error {
			opened := make(chan error, 1)
			// shortcut: on a hung mount the goroutine outlives the deadline until the open returns, accepted for a rare operator call
			go func() {
				dir, err := fs.OpenReadOnly(cfg.Logs, cfg.Dir)
				if err == nil {
					err = dir.Close()
				}
				opened <- err
			}()
			select {
			case err := <-opened:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	default:
		err := fmt.Errorf("storage driver %q is unknown: use s3 or fs", cfg.Driver)
		return func(context.Context) error { return err }
	}
}

func OpenReader(cfg Config) (model.FileReader, error) {
	switch cfg.Driver {
	case "", "s3":
		return s3.New(cfg.S3), nil
	case "fs":
		dir, err := fs.OpenReadOnly(cfg.Logs, cfg.Dir)
		if err != nil {
			return nil, err
		}
		return dir, nil
	default:
		return nil, fmt.Errorf("storage driver %q is unknown: use s3 or fs", cfg.Driver)
	}
}
