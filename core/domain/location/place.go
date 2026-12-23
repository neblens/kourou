package location

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/neblens/kourou/core/domain/model"
)

type Place struct {
	Bucket   string
	Region   string
	Endpoint string
	Stored
}

var ErrUnavailable = errors.New("unavailable")

type Named struct{ ID, Name string }

type Places interface {
	Place(ctx context.Context, name string) (Place, error)
}

func (s Stored) Unwrap(ctx context.Context, keys model.Keys) (Credentials, error) {
	plain := []byte(s.Plaintext)
	if s.Wrapped != "" {
		var err error
		if plain, err = model.Unwrap(ctx, keys, s.Wrapped); err != nil {
			return Credentials{}, fmt.Errorf("unwrap storage location credentials: %w", err)
		}
	}
	var c Credentials
	if err := json.Unmarshal(plain, &c); err != nil {
		return Credentials{}, fmt.Errorf("decode storage location credentials: %w", err)
	}
	return c, nil
}
