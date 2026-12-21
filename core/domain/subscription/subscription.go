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

	"github.com/neblens/kourou/core/domain/model"
)

const (
	maxSubscriptions = 10
	maxURLLength     = 2048
	secretBytes      = 32

	replayClockLeeway = time.Hour
)

var (
	ErrNotFound             = errors.New("not found")
	ErrInvalidSubscription  = errors.New("invalid subscription")
	ErrTooManySubscriptions = fmt.Errorf("%w: an organization has at most %d subscriptions", ErrInvalidSubscription, maxSubscriptions)
	ErrInvalidRetries       = fmt.Errorf("invalid retries: must be %d to %d", MinRetries, MaxRetries)
	ErrInvalidReplay        = fmt.Errorf("invalid replay: since must be within the last %d days", KeptFor/(24*time.Hour))

	errInvalidURL      = fmt.Errorf("%w: url must be an absolute http or https URL without credentials, of at most %d characters", ErrInvalidSubscription, maxURLLength)
	errPlainHTTPClosed = fmt.Errorf("%w: url must be https, since this install opens no range to plain http", ErrInvalidSubscription)
)

type Subscription struct {
	ID            string    `json:"id"`
	URL           string    `json:"url"`
	Secret        string    `json:"secret,omitempty"`
	WrappedSecret string    `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
}

type Settings struct {
	Retries int `json:"retries"`
}

type Repository interface {
	Create(ctx context.Context, organizationID, url, secret, wrappedSecret string, max int) (Subscription, error)
	PlaintextSecrets(ctx context.Context) ([]Subscription, error)
	SetWrappedSecret(ctx context.Context, id, secret, wrappedSecret string) error
	List(ctx context.Context, organizationID string) ([]Subscription, error)
	Delete(ctx context.Context, organizationID, id string) error
	Get(ctx context.Context, organizationID, id string) (Subscription, error)
	Storage(ctx context.Context, organizationID, modelID string, deletedTags map[string]string) (Storage, error)
	Settings(ctx context.Context, organizationID string) (Settings, error)
	SetRetries(ctx context.Context, organizationID string, retries int) error
	Replay(ctx context.Context, organizationID, id string, since time.Time) (Replayed, error)
	Purge(ctx context.Context, before time.Time) error
}

func ReadSettings(ctx context.Context, repo Repository, organizationID string) (Settings, error) {
	return repo.Settings(ctx, organizationID)
}

func SetRetries(ctx context.Context, repo Repository, organizationID string, retries int) (Settings, error) {
	if retries < MinRetries || retries > MaxRetries {
		return Settings{}, ErrInvalidRetries
	}
	if err := repo.SetRetries(ctx, organizationID, retries); err != nil {
		return Settings{}, err
	}
	return Settings{Retries: retries}, nil
}

func Create(ctx context.Context, repo Repository, keys model.Keys, organizationID, rawURL string, plainHTTP bool) (Subscription, error) {
	if err := validURL(rawURL, plainHTTP); err != nil {
		return Subscription{}, err
	}
	random := make([]byte, secretBytes)
	_, _ = rand.Read(random)
	secret := hex.EncodeToString(random)
	stored, wrapped := secret, ""
	if keys != nil {
		var err error
		if wrapped, err = keys.Wrap(ctx, []byte(secret)); err != nil {
			return Subscription{}, fmt.Errorf("wrap subscription secret: %w", err)
		}
		stored = ""
	}
	created, err := repo.Create(ctx, organizationID, rawURL, stored, wrapped, maxSubscriptions)
	if err != nil {
		return Subscription{}, err
	}
	created.Secret, created.WrappedSecret = secret, ""
	return created, nil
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

func Replay(ctx context.Context, repo Repository, organizationID, id string, since, now time.Time) (Replayed, error) {
	if !validID(id) {
		return Replayed{}, ErrNotFound
	}
	if since.Before(now.Add(-KeptFor - replayClockLeeway)) {
		return Replayed{}, ErrInvalidReplay
	}
	return repo.Replay(ctx, organizationID, id, since)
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
