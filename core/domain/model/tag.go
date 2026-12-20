package model

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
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

type MonthDownloads struct {
	Month           string `json:"month"`
	DownloadedBytes int64  `json:"downloaded_bytes"`
}

type TagLimits struct {
	Storage  *int64 `json:"storage_limit,omitempty"`
	Download *int64 `json:"download_limit,omitempty"`
}

type TagUsage struct {
	Value         string           `json:"value"`
	UsedStorage   int64            `json:"used_storage"`
	StorageLimit  int64            `json:"storage_limit"`
	DownloadLimit int64            `json:"download_limit"`
	Downloads     []MonthDownloads `json:"downloads"`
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
	Key              string           `json:"key"`
	Value            string           `json:"value"`
	UsedStorage      int64            `json:"used_storage"`
	StorageLimit     int64            `json:"storage_limit"`
	RemainingStorage int64            `json:"remaining_storage"`
	DownloadLimit    int64            `json:"download_limit"`
	Models           []ModelUsage     `json:"models"`
	Downloads        []MonthDownloads `json:"downloads"`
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

func (l TagLimits) validate() error {
	for _, limit := range []*int64{l.Storage, l.Download} {
		if limit == nil {
			continue
		}
		if err := organization.ValidLimit(*limit); err != nil {
			return err
		}
	}
	return nil
}

func SetTag(ctx context.Context, repo Repository, organizationID, modelID string, t Tag, limits TagLimits) error {
	if !ValidID(modelID) {
		return ErrNotFound
	}
	if err := t.validate(); err != nil {
		return err
	}
	if err := limits.validate(); err != nil {
		return err
	}
	return repo.SetTag(ctx, organizationID, modelID, t, limits, maxTags, maxTagLimits)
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

func StorageByKey(ctx context.Context, repo Repository, organizationID, key string, first, last time.Time) (KeyStorage, error) {
	if err := validKey(key); err != nil {
		return KeyStorage{}, err
	}
	s, err := repo.KeyStorage(ctx, organizationID, key, first, last)
	if err != nil {
		return KeyStorage{}, err
	}
	for i, v := range s.Values {
		s.Values[i].Downloads = everyMonth(first, last, v.Downloads)
	}
	return s, nil
}

func StorageByTag(ctx context.Context, repo Repository, organizationID string, t Tag, first, last time.Time) (TagStorage, error) {
	if err := t.validate(); err != nil {
		return TagStorage{}, err
	}
	s, err := repo.TagStorage(ctx, organizationID, t, first, last)
	if err != nil {
		return TagStorage{}, err
	}
	if len(s.Models) == 0 && s.StorageLimit == organization.Unlimited && s.DownloadLimit == organization.Unlimited && len(s.Downloads) == 0 {
		return TagStorage{}, ErrNotFound
	}
	s.Key, s.Value, s.Downloads = t.Key, t.Value, everyMonth(first, last, s.Downloads)
	for _, m := range s.Models {
		s.UsedStorage += m.UsedStorage
	}
	s.RemainingStorage = remaining(s.StorageLimit, s.UsedStorage)
	return s, nil
}

func everyMonth(first, last time.Time, downloaded []MonthDownloads) []MonthDownloads {
	bytes := make(map[string]int64, len(downloaded))
	for _, d := range downloaded {
		bytes[d.Month] = d.DownloadedBytes
	}
	var all []MonthDownloads
	for m := first; !m.After(last); m = m.AddDate(0, 1, 0) {
		month := m.Format(organization.MonthLayout)
		all = append(all, MonthDownloads{Month: month, DownloadedBytes: bytes[month]})
	}
	return all
}

func SetTagLimits(ctx context.Context, repo Repository, organizationID string, t Tag, limits TagLimits) error {
	if err := t.validate(); err != nil {
		return err
	}
	if err := limits.validate(); err != nil {
		return err
	}
	return repo.SetTagLimits(ctx, organizationID, t, limits, maxTagLimits)
}
