package serviceaccount

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/organization"
)

const (
	keyPrefix    = "kou_"
	keyBytes     = 32
	DefaultGrace = int64(time.Hour / time.Second)
	MaxGrace     = int64(7 * 24 * time.Hour / time.Second)
)

var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrNotFound        = errors.New("service account not found")
	ErrInvalidGrace    = fmt.Errorf("invalid grace: must be 0 to %d seconds", MaxGrace)
)

type ServiceAccount struct {
	ID                   string     `json:"id"`
	OrganizationID       string     `json:"-"`
	Name                 string     `json:"name"`
	CreatedAt            time.Time  `json:"created_at"`
	WithdrawnAt          *time.Time `json:"withdrawn_at"`
	PreviousKeyExpiresAt *time.Time `json:"previous_key_expires_at"`
}

type Registered struct {
	ServiceAccount
	Key string `json:"key"`
}

type Authenticated struct {
	ServiceAccount
	MaxFileSize  *int64
	StorageLimit int64
	RateLimits   map[string]organization.Rate
}

type Authenticator interface {
	ActiveByKeyHash(ctx context.Context, keyHash []byte) (Authenticated, error)
	RateLimits(ctx context.Context, organizationID string) (map[string]organization.Rate, error)
}

type ActiveChecker interface {
	Active(ctx context.Context, serviceAccountID string) (bool, error)
}

type Repository interface {
	Register(ctx context.Context, organizationID, name string, keyHash []byte) (ServiceAccount, error)
	List(ctx context.Context, organizationID, after string, limit int) ([]ServiceAccount, error)
	Withdraw(ctx context.Context, organizationID, id string) error
	Rotate(ctx context.Context, organizationID, id string, keyHash []byte, graceSeconds int64) (ServiceAccount, error)
}

func ValidKey(key string) bool {
	digits, ok := strings.CutPrefix(key, keyPrefix)
	return ok && len(digits) == 2*keyBytes && strings.Trim(digits, "0123456789abcdef") == ""
}

func newKey() string {
	b := make([]byte, keyBytes)
	_, _ = rand.Read(b)
	return keyPrefix + hex.EncodeToString(b)
}

func Register(ctx context.Context, repo Repository, organizationID, name string) (ServiceAccount, string, error) {
	key := newKey()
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
	if !ValidID(id) {
		return ErrNotFound
	}
	return repo.Withdraw(ctx, organizationID, id)
}

func CheckRotation(id string, graceSeconds int64) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	if graceSeconds < 0 || graceSeconds > MaxGrace {
		return ErrInvalidGrace
	}
	return nil
}

func Rotate(ctx context.Context, repo Repository, organizationID, id string, graceSeconds int64) (ServiceAccount, string, error) {
	if err := CheckRotation(id, graceSeconds); err != nil {
		return ServiceAccount{}, "", err
	}
	key := newKey()
	s, err := repo.Rotate(ctx, organizationID, id, hash(key), graceSeconds)
	if err != nil {
		return ServiceAccount{}, "", err
	}
	return s, key, nil
}

func ValidID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}
