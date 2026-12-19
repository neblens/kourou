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
	ErrTooManySubscriptions = fmt.Errorf("%w: an organization has at most %d subscriptions", ErrInvalidSubscription, maxSubscriptions)

	errInvalidURL      = fmt.Errorf("%w: url must be an absolute http or https URL without credentials, of at most %d characters", ErrInvalidSubscription, maxURLLength)
	errPlainHTTPClosed = fmt.Errorf("%w: url must be https, since this install opens no range to plain http", ErrInvalidSubscription)
)

type Subscription struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Secret    string    `json:"secret,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Repository interface {
	Create(ctx context.Context, organizationID, url, secret string, max int) (Subscription, error)
	List(ctx context.Context, organizationID string) ([]Subscription, error)
	Delete(ctx context.Context, organizationID, id string) error
	Get(ctx context.Context, organizationID, id string) (Subscription, error)
	Storage(ctx context.Context, organizationID, modelID string, deletedTags map[string]string) (Storage, error)
}

func Create(ctx context.Context, repo Repository, organizationID, rawURL string, plainHTTP bool) (Subscription, error) {
	if err := validURL(rawURL, plainHTTP); err != nil {
		return Subscription{}, err
	}
	secret := make([]byte, secretBytes)
	_, _ = rand.Read(secret)
	return repo.Create(ctx, organizationID, rawURL, hex.EncodeToString(secret), maxSubscriptions)
}

func List(ctx context.Context, repo Repository, organizationID string) ([]Subscription, error) {
	return repo.List(ctx, organizationID)
}

func Delete(ctx context.Context, repo Repository, organizationID, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	return repo.Delete(ctx, organizationID, id)
}

func validURL(raw string, plainHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxURLLength || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return errInvalidURL
	}
	if u.Scheme == "http" && !plainHTTP {
		return errPlainHTTPClosed
	}
	return nil
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}
