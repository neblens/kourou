package organisation

import (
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

	Unlimited int64 = -1
)

var (
	ErrNotFound     = errors.New("organisation not found")
	ErrInvalidCap   = errors.New("invalid cap")
	ErrInvalidLimit = fmt.Errorf("invalid limit: must be %d for unlimited or at least 0 bytes", Unlimited)
)

type Organisation struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	CreatedAt     time.Time `json:"created_at"`
	MaxFileSize   *int64    `json:"max_file_size"`
	StorageLimit  int64     `json:"storage_limit"`
	DownloadLimit int64     `json:"download_limit"`
	UsedStorage   int64     `json:"used_storage"`
}

type Repository interface {
	Create(ctx context.Context, name string) (Organisation, error)
	List(ctx context.Context) ([]Organisation, error)
	ByID(ctx context.Context, id string) (Organisation, error)
	Update(ctx context.Context, id string, p Patch) (Organisation, error)
	Usage(ctx context.Context, month time.Time) ([]Usage, error)
	UsageByID(ctx context.Context, id string, month time.Time) (Usage, error)
}

type Patch struct {
	SetsMaxFileSize bool
	MaxFileSize     *int64
	StorageLimit    *int64
	DownloadLimit   *int64
}

func Find(ctx context.Context, repo Repository, id string) (Organisation, error) {
	if !validID(id) {
		return Organisation{}, ErrNotFound
	}
	return repo.ByID(ctx, id)
}

func Update(ctx context.Context, repo Repository, id string, p Patch) (Organisation, error) {
	if !validID(id) {
		return Organisation{}, ErrNotFound
	}
	return repo.Update(ctx, id, p)
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

func ValidCap(size int64) error {
	if size < MinFileCap || size > MaxFileCap {
		return fmt.Errorf("%w: must be %d to %d bytes", ErrInvalidCap, MinFileCap, MaxFileCap)
	}
	return nil
}

func ValidLimit(limit int64) error {
	if limit < Unlimited {
		return ErrInvalidLimit
	}
	return nil
}

func ParseDefaultCap(value string) (int64, error) {
	if value == "" {
		return defaultCap, nil
	}
	size, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, errors.New("must be a number of bytes")
	}
	if err := ValidCap(size); err != nil {
		return 0, err
	}
	return size, nil
}
