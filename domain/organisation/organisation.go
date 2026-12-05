package organisation

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
	"uuid"
)

const (
	MinFileCap = 1 << 20
	MaxFileCap = 9_999 * (5 << 30)
	defaultCap = 2 << 30
)

var (
	ErrNotFound   = errors.New("organisation not found")
	ErrInvalidCap = errors.New("invalid cap")
)

type Organisation struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	CreatedAt      time.Time `json:"created_at"`
	MaxArchiveSize *int64    `json:"max_archive_size"`
}

type Repository interface {
	Create(ctx context.Context, name string) (Organisation, error)
	List(ctx context.Context) ([]Organisation, error)
	ByID(ctx context.Context, id string) (Organisation, error)
	SetCap(ctx context.Context, id string, maxArchiveSize *int64) (Organisation, error)
}

func Find(ctx context.Context, repo Repository, id string) (Organisation, error) {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return Organisation{}, ErrNotFound
	}
	return repo.ByID(ctx, id)
}

func ValidCap(size int64) error {
	if size < MinFileCap || size > MaxFileCap {
		return fmt.Errorf("%w: must be %d to %d bytes", ErrInvalidCap, MinFileCap, MaxFileCap)
	}
	return nil
}

func (o Organisation) WithDefaultCap(size int64) Organisation {
	o.MaxArchiveSize = cmp.Or(o.MaxArchiveSize, &size)
	return o
}

func ParseDefaultCap(value string) (int64, error) {
	if value == "" {
		return defaultCap, nil
	}
	size, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, errors.New("MAX_ARCHIVE_SIZE must be a number of bytes")
	}
	if err := ValidCap(size); err != nil {
		return 0, fmt.Errorf("MAX_ARCHIVE_SIZE: %w", err)
	}
	return size, nil
}
