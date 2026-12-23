package storage

import (
	"context"
	"fmt"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
)

func NewResolver(defaultStorage model.Storage, places location.Places, keys model.Keys) model.Resolver[model.Storage] {
	return func(ctx context.Context, name string) (model.Storage, error) {
		if name == model.DefaultLocation {
			return defaultStorage, nil
		}
		return openPlace(ctx, places, keys, name)
	}
}

func NewReaderResolver(defaultStorage model.FileReader, places location.Places, keys model.Keys) model.Resolver[model.FileReader] {
	return func(ctx context.Context, name string) (model.FileReader, error) {
		if name == model.DefaultLocation {
			return defaultStorage, nil
		}
		return openPlace(ctx, places, keys, name)
	}
}

func openPlace(ctx context.Context, places location.Places, keys model.Keys, name string) (*s3.Bucket, error) {
	place, err := places.Place(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("open storage location %q: %w", name, err)
	}
	c, err := place.Unwrap(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("open storage location %q: %w", name, err)
	}
	return s3.New(s3.Config{Endpoint: place.Endpoint, Region: place.Region, Bucket: place.Bucket, AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey}), nil
}
