package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const maxIdempotencyKeyLength = 255

var (
	ErrInvalidIdempotencyKey = fmt.Errorf("invalid idempotency key: must be 1 to %d printable ASCII characters", maxIdempotencyKeyLength)
	ErrIdempotencyKeyReused  = errors.New("this idempotency key was already used for a different request")
)

type Idempotency struct {
	Key     string
	Request string
}

func newIdempotency(key string, request any) (Idempotency, error) {
	if key == "" {
		return Idempotency{}, nil
	}
	if len(key) > maxIdempotencyKeyLength || strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r > '~' }) {
		return Idempotency{}, ErrInvalidIdempotencyKey
	}
	data, err := json.Marshal(request)
	if err != nil {
		return Idempotency{}, fmt.Errorf("encode request: %w", err)
	}
	sum := sha256.Sum256(data)
	return Idempotency{Key: key, Request: hex.EncodeToString(sum[:])}, nil
}

func previous(ctx context.Context, repo Repository, organizationID string, id Idempotency) (FileRef, bool, error) {
	if id.Key == "" {
		return FileRef{}, false, nil
	}
	request, f, err := repo.IdempotentCreation(ctx, organizationID, id.Key)
	if errors.Is(err, ErrNotFound) {
		return FileRef{}, false, nil
	}
	if err != nil {
		return FileRef{}, false, err
	}
	if request != id.Request {
		return FileRef{}, false, ErrIdempotencyKeyReused
	}
	return f, true, nil
}

func replay[T any](ctx context.Context, repo Repository, organizationID string, id Idempotency, created T, err error, existing func(FileRef) (T, error)) (T, error) {
	if err == nil {
		return created, err
	}
	f, found, lookupErr := previous(ctx, repo, organizationID, id)
	if lookupErr != nil {
		return created, lookupErr
	}
	if !found {
		return created, err
	}
	return existing(f)
}
