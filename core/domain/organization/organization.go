package organization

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
	MaxFileCap = 9_999 * (4 << 30)
	defaultCap = 2 << 30

	MinPendingNotifications    = 100
	DefaultReplayNotifications = 1000

	Unlimited int64 = -1
)

var (
	ErrNotFound     = errors.New("organization not found")
	ErrInvalidCap   = errors.New("invalid cap")
	ErrInvalidLimit = fmt.Errorf("invalid limit: must be %d for unlimited or at least 0 bytes", Unlimited)
)

type Organization struct {
	ID                      string          `json:"id"`
	Name                    string          `json:"name"`
	CreatedAt               time.Time       `json:"created_at"`
	MaxFileSize             *int64          `json:"max_file_size"`
	StorageLimit            int64           `json:"storage_limit"`
	DownloadLimit           int64           `json:"download_limit"`
	UsedStorage             int64           `json:"used_storage"`
	RateLimits              map[string]Rate `json:"rate_limits"`
	NotificationRetries     int             `json:"notification_retries"`
	MaxPendingNotifications *int            `json:"max_pending_notifications"`
	MaxReplayNotifications  *int            `json:"max_replay_notifications"`
	StorageLocation         string          `json:"storage_location"`
}

type Repository interface {
	Create(ctx context.Context, name, storageLocation string) (Organization, error)
	List(ctx context.Context, after string, limit int) ([]Organization, error)
	ByID(ctx context.Context, id string) (Organization, error)
	Update(ctx context.Context, id string, p Patch) (Organization, error)
	Usage(ctx context.Context, month time.Time) ([]Usage, error)
	UsageByID(ctx context.Context, id string, month time.Time) (Usage, error)
}

type Patch struct {
	SetsMaxFileSize             bool
	MaxFileSize                 *int64
	StorageLimit                *int64
	DownloadLimit               *int64
	RateLimits                  map[string]*Rate
	SetsMaxPendingNotifications bool
	MaxPendingNotifications     *int
	SetsMaxReplayNotifications  bool
	MaxReplayNotifications      *int
	StorageLocation             *string
}

func Find(ctx context.Context, repo Repository, id string) (Organization, error) {
	if !ValidID(id) {
		return Organization{}, ErrNotFound
	}
	return repo.ByID(ctx, id)
}

func Update(ctx context.Context, repo Repository, id string, p Patch) (Organization, error) {
	if !ValidID(id) {
		return Organization{}, ErrNotFound
	}
	return repo.Update(ctx, id, p)
}

func ValidID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

func ValidCap(size int64) error {
	if size < MinFileCap || size > MaxFileCap {
		return fmt.Errorf("%w: must be %d to %d bytes", ErrInvalidCap, MinFileCap, MaxFileCap)
	}
	return nil
}

func ValidPendingNotifications(n int) error {
	if n < MinPendingNotifications {
		return fmt.Errorf("%w: must be at least %d pending notifications", ErrInvalidCap, MinPendingNotifications)
	}
	return nil
}

func ValidReplayNotifications(n int) error {
	if n < 1 {
		return fmt.Errorf("%w: must be at least 1 notification per replay", ErrInvalidCap)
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

func ParseDefaultPendingNotifications(value string) (int, error) {
	if value == "" {
		return MinPendingNotifications, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, errors.New("must be a whole number")
	}
	if err := ValidPendingNotifications(n); err != nil {
		return 0, err
	}
	return n, nil
}
