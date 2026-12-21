package model

import (
	"context"
	"io"
)

type FileReader interface {
	Get(ctx context.Context, key string, offset int64) (io.ReadCloser, error)
}

type Storage interface {
	FileReader
	Delete(ctx context.Context, keys ...string) error
}

func ValidID(id string) bool { return len(id) == 36 }
