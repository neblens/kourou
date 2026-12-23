package location

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/model"
)

const DefaultRegion = "us-east-1"

var (
	ErrInvalid     = errors.New("invalid storage location")
	ErrNotFound    = errors.New("storage location not found")
	ErrNameTaken   = errors.New("a storage location already has this name")
	ErrUnprotected = errors.New("the other processes or a declared storage location use a master key and the admin process has none, so these credentials would be stored in plaintext: set ADMIN_MASTER_KEY_DRIVER, ADMIN_MASTER_KEY_URL, ADMIN_MASTER_KEY_NAME and ADMIN_MASTER_KEY_TOKEN")

	errInvalidName     = fmt.Errorf("%w: name must be 1 to 63 characters of a-z, 0-9, '.', '_' or '-', starting with a letter or digit, and not %s", ErrInvalid, model.DefaultLocation)
	errInvalidEndpoint = fmt.Errorf("%w: endpoint must be empty or an http or https URL with a host, and no user info, query or fragment", ErrInvalid)
	validName          = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
)

type Location struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Bucket    string    `json:"bucket"`
	Region    string    `json:"region"`
	Endpoint  string    `json:"endpoint"`
	CreatedAt time.Time `json:"created_at"`
}

type Credentials struct {
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

type CredentialPairs struct {
	API     *Credentials `json:"api_credentials,omitempty"`
	Devices *Credentials `json:"devices_credentials,omitempty"`
}

type Declaration struct {
	Name     string `json:"name"`
	Bucket   string `json:"bucket"`
	Region   string `json:"region,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	CredentialPairs
}

type Stored struct{ Plaintext, Wrapped string }

type StoredPairs struct{ API, Devices *Stored }

type Repository interface {
	Create(ctx context.Context, d Declaration, stored StoredPairs) (Location, error)
	List(ctx context.Context, after string, limit int) ([]Location, error)
	SetCredentials(ctx context.Context, name string, stored StoredPairs) (Location, error)
	Delete(ctx context.Context, name string) error
	HasWrapped(ctx context.Context) (bool, error)
}

func ValidName(name string) bool { return validName.MatchString(name) }

func Create(ctx context.Context, repo Repository, keys model.Keys, installs install.Repository, d Declaration) (Location, error) {
	if err := d.ValidatePlace(); err != nil {
		return Location{}, err
	}
	d.Region = cmp.Or(d.Region, DefaultRegion)
	if d.API == nil || d.Devices == nil {
		return Location{}, fmt.Errorf("%w: api_credentials and devices_credentials are required", ErrInvalid)
	}
	stored, err := protect(ctx, keys, installs, d.CredentialPairs)
	if err != nil {
		return Location{}, err
	}
	if keys == nil {
		wrapped, err := repo.HasWrapped(ctx)
		if err != nil {
			return Location{}, err
		}
		if wrapped {
			return Location{}, ErrUnprotected
		}
	}
	return repo.Create(ctx, d, stored)
}

func SetCredentials(ctx context.Context, repo Repository, keys model.Keys, installs install.Repository, name string, pairs CredentialPairs) (Location, error) {
	if !ValidName(name) {
		return Location{}, ErrNotFound
	}
	if pairs == (CredentialPairs{}) {
		return Location{}, fmt.Errorf("%w: give api_credentials, devices_credentials or both", ErrInvalid)
	}
	stored, err := protect(ctx, keys, installs, pairs)
	if err != nil {
		return Location{}, err
	}
	return repo.SetCredentials(ctx, name, stored)
}

func Delete(ctx context.Context, repo Repository, name string) error {
	if !ValidName(name) {
		return ErrNotFound
	}
	return repo.Delete(ctx, name)
}

func (d Declaration) ValidatePlace() error {
	if !ValidName(d.Name) || d.Name == model.DefaultLocation {
		return errInvalidName
	}
	if !oneWord(d.Bucket) {
		return fmt.Errorf("%w: bucket is required, without spaces or control characters", ErrInvalid)
	}
	if d.Region != "" && !oneWord(d.Region) {
		return fmt.Errorf("%w: region must hold no space or control character", ErrInvalid)
	}
	if d.Endpoint != "" && !validEndpoint(d.Endpoint) {
		return errInvalidEndpoint
	}
	return nil
}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && oneWord(raw) && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#")
}

func oneWord(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || model.Invisible(r) })
}

func (c *Credentials) validate(field string) error {
	if c != nil && (!oneWord(c.AccessKeyID) || !oneWord(c.SecretAccessKey)) {
		return fmt.Errorf("%w: %s needs an access_key_id and a secret_access_key, without spaces or control characters", ErrInvalid, field)
	}
	return nil
}

func protect(ctx context.Context, keys model.Keys, installs install.Repository, pairs CredentialPairs) (StoredPairs, error) {
	if err := cmp.Or(pairs.API.validate("api_credentials"), pairs.Devices.validate("devices_credentials")); err != nil {
		return StoredPairs{}, err
	}
	if keys == nil {
		instances, err := installs.Instances(ctx, time.Now().Add(-install.LateAfter))
		if err != nil {
			return StoredPairs{}, err
		}
		if install.MasterKeyOf(instances) != nil {
			return StoredPairs{}, ErrUnprotected
		}
	}
	api, err := pairs.API.protect(ctx, keys)
	if err != nil {
		return StoredPairs{}, err
	}
	devices, err := pairs.Devices.protect(ctx, keys)
	if err != nil {
		return StoredPairs{}, err
	}
	return StoredPairs{API: api, Devices: devices}, nil
}

func (c *Credentials) protect(ctx context.Context, keys model.Keys) (*Stored, error) {
	if c == nil {
		return nil, nil
	}
	plain, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("encode storage location credentials: %w", err)
	}
	if keys == nil {
		return &Stored{Plaintext: string(plain)}, nil
	}
	wrapped, err := keys.Wrap(ctx, plain)
	if err != nil {
		return nil, fmt.Errorf("wrap storage location credentials: %w", err)
	}
	return &Stored{Wrapped: wrapped}, nil
}
