package organisation

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"
)

const (
	MinFileCap = 1 << 20
	MaxFileCap = 9_999 * (5 << 30)
)

var (
	ErrNotFound   = errors.New("organisation not found")
	ErrInvalidCap = errors.New("invalid cap")
)

type Organisation struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	CreatedAt      time.Time `json:"created_at"`
	MaxConfigSize  *int64    `json:"max_config_size"`
	MaxWeightsSize *int64    `json:"max_weights_size"`
}

type Repository interface {
	Create(ctx context.Context, name string) (Organisation, error)
	List(ctx context.Context) ([]Organisation, error)
	ByID(ctx context.Context, id string) (Organisation, error)
	SetCaps(ctx context.Context, id string, maxConfigSize, maxWeightsSize *int64) (Organisation, error)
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
