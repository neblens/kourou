package subscription

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"time"
	"uuid"
)

const (
	maxSubscriptions = 10
	maxURLLength     = 2048
	secretBytes      = 32
)

var (
	ErrNotFound             = errors.New("not found")
	ErrInvalidSubscription  = errors.New("invalid subscription")
	ErrTooManySubscriptions = fmt.Errorf("%w: an organisation has at most %d subscriptions", ErrInvalidSubscription, maxSubscriptions)

	errInvalidURL = fmt.Errorf("%w: url must be an absolute https URL without credentials, of at most %d characters", ErrInvalidSubscription, maxURLLength)
)

type Subscription struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Secret    string    `json:"secret,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Repository interface {
	Create(ctx context.Context, organisationID, url, secret string, max int) (Subscription, error)
	List(ctx context.Context, organisationID string) ([]Subscription, error)
	Delete(ctx context.Context, organisationID, id string) error
	Get(ctx context.Context, organisationID, id string) (Subscription, error)
}

func Create(ctx context.Context, repo Repository, organisationID, rawURL string) (Subscription, error) {
	if err := validURL(rawURL); err != nil {
		return Subscription{}, err
	}
	secret := make([]byte, secretBytes)
	_, _ = rand.Read(secret)
	return repo.Create(ctx, organisationID, rawURL, hex.EncodeToString(secret), maxSubscriptions)
}

func List(ctx context.Context, repo Repository, organisationID string) ([]Subscription, error) {
	return repo.List(ctx, organisationID)
}

func Delete(ctx context.Context, repo Repository, organisationID, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	return repo.Delete(ctx, organisationID, id)
}

func validURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxURLLength || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errInvalidURL
	}
	return nil
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}
