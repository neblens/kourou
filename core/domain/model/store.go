package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"
	"uuid"
)

const (
	DefaultUploadLifetime = int64(24 * time.Hour / time.Second)
	minUploadLifetime     = int64(time.Hour / time.Second)
	maxUploadLifetime     = int64(30 * 24 * time.Hour / time.Second)
)

func StartUpload(ctx context.Context, repo Repository, storage Storage, organisationID, modelID string, v Version, maxSize func() (int64, error), lifetimeSeconds int64) (UploadStatus, error) {
	if !validID(modelID) {
		return UploadStatus{}, ErrNotFound
	}
	sha256, err := parseSHA256(v.SHA256)
	if err != nil {
		return UploadStatus{}, err
	}
	v.ID, v.SHA256 = uuid.NewV7().String(), sha256
	f := FileRef{ModelID: modelID, VersionID: v.ID}
	return start(ctx, storage, organisationID, f, v.Size, maxSize, lifetimeSeconds, func(expiresAt time.Time, u Upload) error {
		return repo.CreateVersion(ctx, organisationID, modelID, v, expiresAt, u)
	})
}

func start(ctx context.Context, storage Storage, organisationID string, f FileRef, size int64, maxSize func() (int64, error), lifetimeSeconds int64, create func(expiresAt time.Time, u Upload) error) (UploadStatus, error) {
	if size < 1 {
		return UploadStatus{}, fmt.Errorf("%w: size must be at least 1 byte", ErrInvalidUpload)
	}
	if lifetimeSeconds < minUploadLifetime || lifetimeSeconds > maxUploadLifetime {
		return UploadStatus{}, fmt.Errorf("%w: upload lifetime must be %d to %d seconds", ErrInvalidUpload, minUploadLifetime, maxUploadLifetime)
	}
	limit, err := maxSize()
	if err != nil {
		return UploadStatus{}, err
	}
	if size > limit {
		return UploadStatus{}, fmt.Errorf("%w: larger than %d bytes", ErrTooLarge, limit)
	}
	object := uuid.NewV7().String()
	key := f.objectKey(organisationID, object)
	uploadID, err := storage.CreateUpload(ctx, key)
	if err != nil {
		return UploadStatus{}, err
	}
	u := Upload{Size: size, Object: object, StorageUploadID: uploadID}
	expiresAt := time.Now().Add(time.Duration(lifetimeSeconds) * time.Second).Truncate(time.Second).UTC()
	if err := create(expiresAt, u); err != nil {
		abort(ctx, storage, key, u.StorageUploadID)
		return UploadStatus{}, err
	}
	return UploadStatus{ID: f.ID(), UploadExpiresAt: expiresAt, File: f}, nil
}

func abort(ctx context.Context, storage Storage, key, uploadID string) {
	if err := storage.AbortUpload(context.WithoutCancel(ctx), key, uploadID); err != nil {
		slog.Error("abort upload", "key", key, "error", err)
	}
}

type cappedReader struct {
	r         io.Reader
	limit     int64
	remaining int64
	err       error
}

func (c *cappedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.remaining -= int64(n)
	if c.remaining < 0 {
		c.err = fmt.Errorf("%w: larger than %d bytes", ErrTooLarge, c.limit)
		return n, c.err
	}
	if errors.Is(err, io.EOF) && c.remaining > 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && !errors.Is(err, io.EOF) {
		c.err = unreadableBody{err}
		return n, c.err
	}
	return n, err
}

type unreadableBody struct {
	cause error
}

func (e unreadableBody) Error() string {
	return ErrInvalidUpload.Error() + ": body cut off or unreadable"
}

func (e unreadableBody) Unwrap() []error {
	return []error{ErrInvalidUpload, e.cause}
}
