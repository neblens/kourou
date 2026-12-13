package operator

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxNameLength = 64
	nameSigns     = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"
)

var (
	ErrInvalidName        = fmt.Errorf("invalid operator name: must be 1 to %d characters of A-Z, a-z, 0-9, '.', '_' or '-', and not ., .. or _default", maxNameLength)
	ErrInvalidCertificate = errors.New("invalid certificate")
	ErrNotFound           = errors.New("operator not found")
	ErrConflict           = errors.New("the name or the certificate is already an active operator's")
	ErrRevoked            = errors.New("the certificate is revoked and can never be registered again")
	ErrSelfRevoke         = errors.New("an operator cannot revoke the certificate it calls with")
	ErrUnauthenticated    = errors.New("the calling certificate is no longer an active operator")
	ErrUnknownAfter       = errors.New("after is no registered operator's fingerprint")
	ErrNotSelf            = errors.New("an operator renews only its own certificate")
	ErrNameMismatch       = fmt.Errorf("%w: its common name is not the renewed operator's", ErrInvalidCertificate)
)

type Operator struct {
	Name        string     `json:"name"`
	Fingerprint string     `json:"fingerprint"`
	CreatedAt   time.Time  `json:"created_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
}

type Repository interface {
	Register(ctx context.Context, name, fingerprint string) (Operator, error)
	List(ctx context.Context, after string, limit int) ([]Operator, error)
	Revoke(ctx context.Context, name, callerFingerprint string) error
	Active(ctx context.Context, fingerprint string) (bool, error)
	Renew(ctx context.Context, name, callerFingerprint, newFingerprint string) (Operator, error)
}

func ValidName(name string) error {
	if name == "" || len(name) > maxNameLength || name == "." || name == ".." || name == "_default" || strings.Trim(name, nameSigns) != "" {
		return ErrInvalidName
	}
	return nil
}

func Revoke(ctx context.Context, repo Repository, name, callerFingerprint string) error {
	if ValidName(name) != nil {
		return ErrNotFound
	}
	return repo.Revoke(ctx, name, callerFingerprint)
}

func Renew(ctx context.Context, repo Repository, name, callerFingerprint string, certPEM []byte, pool *x509.CertPool, now time.Time) (Operator, error) {
	commonName, fingerprint, err := CheckCertificate(certPEM, pool, now)
	if err != nil {
		return Operator{}, err
	}
	if commonName != name {
		return Operator{}, ErrNameMismatch
	}
	return repo.Renew(ctx, name, callerFingerprint, fingerprint)
}
