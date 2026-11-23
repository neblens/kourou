package organisation

import (
	"context"
	"errors"
	"time"
	"uuid"
)

var ErrNotFound = errors.New("organisation not found")

type Organisation struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type Repository interface {
	Create(ctx context.Context, name string) (Organisation, error)
	List(ctx context.Context) ([]Organisation, error)
	ByID(ctx context.Context, id string) (Organisation, error)
}

func Find(ctx context.Context, repo Repository, id string) (Organisation, error) {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return Organisation{}, ErrNotFound
	}
	return repo.ByID(ctx, id)
}
