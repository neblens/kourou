package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
)

const locationCheckTimeout = 10 * time.Second

type named struct {
	model.Storage
	location string
}

func (n named) CreateUpload(ctx context.Context, key string) (string, error) {
	uploadID, err := n.Storage.CreateUpload(ctx, key)
	return uploadID, n.unavailable(ctx, err)
}

func (n named) PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error) {
	etag, err := n.Storage.PutPart(ctx, key, uploadID, part, r, size)
	return etag, n.unavailable(ctx, err)
}

func (n named) CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error {
	return n.unavailable(ctx, n.Storage.CompleteUpload(ctx, key, uploadID, etags))
}

func (n named) Get(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	body, err := n.Storage.Get(ctx, key, offset)
	return body, n.unavailable(ctx, err)
}

func (n named) unavailable(ctx context.Context, err error) error {
	if err == nil || errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrUploadGone) || errors.Is(err, model.ErrChecksumMismatch) {
		return err
	}
	return fmt.Errorf("storage location %q %w: %w", n.location, location.ErrUnavailable, err)
}

type LocationNames func(ctx context.Context) ([]location.Named, error)

func NewLocationCheck(names LocationNames, places location.Places, keys model.Keys) install.LocationCheck {
	return func(ctx context.Context) ([]install.LocationFailure, error) {
		ctx, cancel := context.WithTimeout(ctx, locationCheckTimeout)
		defer cancel()
		locations, err := names(ctx)
		if err != nil {
			return nil, err
		}
		failed := make([]install.LocationFailure, len(locations))
		var checks sync.WaitGroup
		for i, l := range locations {
			checks.Go(func() {
				bucket, err := openPlace(ctx, places, keys, l.Name)
				if err == nil {
					err = bucket.Reach(ctx)
				}
				if !errors.Is(err, model.ErrLocationGone) {
					failed[i] = install.LocationFailure{ID: l.ID, Name: l.Name, Err: err}
				}
			})
		}
		checks.Wait()
		return slices.DeleteFunc(failed, func(f install.LocationFailure) bool { return f.Err == nil }), nil
	}
}
