package model

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/neblens/kourou/core/domain/organization"
)

const (
	maxTags           = 20
	maxTagLimits      = 1000
	maxTagValueLength = 255
)

var (
	ErrInvalidTag       = errors.New("invalid tag")
	ErrTooManyTags      = fmt.Errorf("%w: a model carries at most %d tags", ErrInvalidTag, maxTags)
	ErrTooManyTagLimits = fmt.Errorf("%w: an organization limits at most %d tags", ErrInvalidTag, maxTagLimits)

	errInvalidTagKey   = fmt.Errorf("%w: key must be 1 to 63 characters of a-z, 0-9, '.', '_' or '-', starting with a letter or digit", ErrInvalidTag)
	errInvalidTagValue = fmt.Errorf("%w: value must be 1 to %d characters other than '.' or '..', with no control character, bidi control, zero-width space or surrounding space", ErrInvalidTag, maxTagValueLength)
	tagKey             = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
)

type Tag struct {
	Key   string
	Value string
}

type TagUsage struct {
	Value        string `json:"value"`
	UsedStorage  int64  `json:"used_storage"`
	StorageLimit int64  `json:"storage_limit"`
}

type TagTotal struct {
	Key          string `json:"key"`
	Value        string `json:"value"`
	UsedStorage  int64  `json:"used_storage"`
	StorageLimit int64  `json:"storage_limit"`
}

type KeyStorage struct {
	Key      string     `json:"key"`
	Values   []TagUsage `json:"values"`
	Untagged int64      `json:"untagged"`
}

type ModelUsage struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	UsedStorage int64  `json:"used_storage"`
}

type TagStorage struct {
	Key              string       `json:"key"`
	Value            string       `json:"value"`
	UsedStorage      int64        `json:"used_storage"`
	StorageLimit     int64        `json:"storage_limit"`
	RemainingStorage int64        `json:"remaining_storage"`
	Models           []ModelUsage `json:"models"`
}

func validKey(key string) error {
	if !tagKey.MatchString(key) {
		return errInvalidTagKey
	}
	return nil
}

func (t Tag) validate() error {
	if err := validKey(t.Key); err != nil {
		return err
	}
	v := t.Value
	if v == "" || v == "." || v == ".." || !utf8.ValidString(v) || utf8.RuneCountInString(v) > maxTagValueLength || strings.TrimSpace(v) != v || strings.ContainsFunc(v, Invisible) {
		return errInvalidTagValue
	}
	return nil
}

func parseTags(tags []Tag) (map[string]string, error) {
	if len(tags) > maxTags {
		return nil, ErrTooManyTags
	}
	parsed := make(map[string]string, len(tags))
	for _, t := range tags {
		if err := t.validate(); err != nil {
			return nil, err
		}
		if _, twice := parsed[t.Key]; twice {
			return nil, fmt.Errorf("%w: key %s is given twice", ErrInvalidTag, t.Key)
		}
		parsed[t.Key] = t.Value
	}
	return parsed, nil
}

func ListModels(ctx context.Context, repo Repository, organizationID string, tag Tag, after string, limit int) ([]Model, error) {
	if tag != (Tag{}) {
		if err := tag.validate(); err != nil {
			return nil, err
		}
	}
	if err := validPage(after, limit); err != nil {
		return nil, err
	}
	return repo.ListModels(ctx, organizationID, tag, after, limit)
}

func SetTag(ctx context.Context, repo Repository, organizationID, modelID string, t Tag) error {
	if !ValidID(modelID) {
		return ErrNotFound
	}
	if err := t.validate(); err != nil {
		return err
	}
	return repo.SetTag(ctx, organizationID, modelID, t, maxTags)
}

func RemoveTag(ctx context.Context, repo Repository, organizationID, modelID, key string) error {
	if !ValidID(modelID) {
		return ErrNotFound
	}
	if err := validKey(key); err != nil {
		return err
	}
	return repo.RemoveTag(ctx, organizationID, modelID, key)
}

func StorageByKey(ctx context.Context, repo Repository, organizationID, key string) (KeyStorage, error) {
	if err := validKey(key); err != nil {
		return KeyStorage{}, err
	}
	return repo.KeyStorage(ctx, organizationID, key)
}

func StorageByTag(ctx context.Context, repo Repository, organizationID string, t Tag) (TagStorage, error) {
	if err := t.validate(); err != nil {
		return TagStorage{}, err
	}
	models, limit, err := repo.TagStorage(ctx, organizationID, t)
	if err != nil {
		return TagStorage{}, err
	}
	if len(models) == 0 && limit == organization.Unlimited {
		return TagStorage{}, ErrNotFound
	}
	s := TagStorage{Key: t.Key, Value: t.Value, StorageLimit: limit, Models: models}
	for _, m := range models {
		s.UsedStorage += m.UsedStorage
	}
	s.RemainingStorage = remaining(limit, s.UsedStorage)
	return s, nil
}

func SetTagLimit(ctx context.Context, repo Repository, organizationID string, t Tag, limit int64) error {
	if err := t.validate(); err != nil {
		return err
	}
	if err := organization.ValidLimit(limit); err != nil {
		return err
	}
	return repo.SetTagLimit(ctx, organizationID, t, limit, maxTagLimits)
}
