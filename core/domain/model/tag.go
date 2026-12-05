package model

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxTags           = 20
	maxTagValueLength = 255
)

var (
	ErrInvalidTag  = errors.New("invalid tag")
	ErrTooManyTags = fmt.Errorf("%w: a model carries at most %d tags", ErrInvalidTag, maxTags)

	errInvalidTagKey   = fmt.Errorf("%w: key must be 1 to 63 characters of a-z, 0-9, '.', '_' or '-', starting with a letter or digit", ErrInvalidTag)
	errInvalidTagValue = fmt.Errorf("%w: value must be 1 to %d characters other than '.' or '..', with no control or format character or surrounding space", ErrInvalidTag, maxTagValueLength)
	tagKey             = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
)

type Tag struct {
	Key   string
	Value string
}

type TagUsage struct {
	Value       string `json:"value"`
	UsedStorage int64  `json:"used_storage"`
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
	Key         string       `json:"key"`
	Value       string       `json:"value"`
	UsedStorage int64        `json:"used_storage"`
	Models      []ModelUsage `json:"models"`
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
	invisible := func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf) }
	if v == "" || v == "." || v == ".." || !utf8.ValidString(v) || utf8.RuneCountInString(v) > maxTagValueLength || strings.TrimSpace(v) != v || strings.ContainsFunc(v, invisible) {
		return errInvalidTagValue
	}
	return nil
}

func ListModels(ctx context.Context, repo Repository, organisationID string, tag Tag) ([]Model, error) {
	if tag == (Tag{}) {
		return repo.ListModels(ctx, organisationID, tag)
	}
	if err := tag.validate(); err != nil {
		return nil, err
	}
	return repo.ListModels(ctx, organisationID, tag)
}

func SetTag(ctx context.Context, repo Repository, organisationID, modelID string, t Tag) error {
	if !validID(modelID) {
		return ErrNotFound
	}
	if err := t.validate(); err != nil {
		return err
	}
	return repo.SetTag(ctx, organisationID, modelID, t, maxTags)
}

func RemoveTag(ctx context.Context, repo Repository, organisationID, modelID, key string) error {
	if !validID(modelID) {
		return ErrNotFound
	}
	if err := validKey(key); err != nil {
		return err
	}
	return repo.RemoveTag(ctx, organisationID, modelID, key)
}

func StorageByKey(ctx context.Context, repo Repository, organisationID, key string) (KeyStorage, error) {
	if err := validKey(key); err != nil {
		return KeyStorage{}, err
	}
	return repo.KeyStorage(ctx, organisationID, key)
}

func StorageByTag(ctx context.Context, repo Repository, organisationID string, t Tag) (TagStorage, error) {
	if err := t.validate(); err != nil {
		return TagStorage{}, err
	}
	models, err := repo.TaggedModels(ctx, organisationID, t)
	if err != nil {
		return TagStorage{}, err
	}
	if len(models) == 0 {
		return TagStorage{}, ErrNotFound
	}
	s := TagStorage{Key: t.Key, Value: t.Value, Models: models}
	for _, m := range models {
		s.UsedStorage += m.UsedStorage
	}
	return s, nil
}
