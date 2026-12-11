package serviceaccount

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"uuid"
)

const (
	keyPrefix = "kou_"
	keyBytes  = 32
)

var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrNotFound        = errors.New("service account not found")
)

type ServiceAccount struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"-"`
	Name           string     `json:"name"`
	CreatedAt      time.Time  `json:"created_at"`
	WithdrawnAt    *time.Time `json:"withdrawn_at"`
}

type Registered struct {
	ServiceAccount
	Key string `json:"key"`
}

type Authenticated struct {
	ServiceAccount
	MaxFileSize  *int64
	StorageLimit int64
}

type Authenticator interface {
	ActiveByKeyHash(ctx context.Context, keyHash []byte) (Authenticated, error)
}

type ActiveChecker interface {
	Active(ctx context.Context, serviceAccountID string) (bool, error)
}

type Repository interface {
	Register(ctx context.Context, organizationID, name string, keyHash []byte) (ServiceAccount, error)
	List(ctx context.Context, organizationID string) ([]ServiceAccount, error)
	Withdraw(ctx context.Context, organizationID, id string) error
}

func ValidKey(key string) bool {
	digits, ok := strings.CutPrefix(key, keyPrefix)
	return ok && len(digits) == 2*keyBytes && strings.Trim(digits, "0123456789abcdef") == ""
}

func Register(ctx context.Context, repo Repository, organizationID, name string) (ServiceAccount, string, error) {
	b := make([]byte, keyBytes)
	_, _ = rand.Read(b)
	key := keyPrefix + hex.EncodeToString(b)
	s, err := repo.Register(ctx, organizationID, name, hash(key))
	if err != nil {
		return ServiceAccount{}, "", err
	}
	return s, key, nil
}

func Authenticate(ctx context.Context, repo Authenticator, key string) (Authenticated, error) {
	s, err := repo.ActiveByKeyHash(ctx, hash(key))
	if errors.Is(err, ErrNotFound) {
		return Authenticated{}, ErrUnauthenticated
	}
	return s, err
}

func hash(key string) []byte {
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}

func Withdraw(ctx context.Context, repo Repository, organizationID, id string) error {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return ErrNotFound
	}
	return repo.Withdraw(ctx, organizationID, id)
}
