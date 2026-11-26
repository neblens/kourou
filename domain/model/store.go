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

func StartUpload(ctx context.Context, repo Repository, storage Storage, organisationID, modelID string, v Version, maxSize, lifetimeSeconds int64) (UploadStatus, error) {
	if !validID(modelID) {
		return UploadStatus{}, ErrNotFound
	}
	var err error
	if v.SHA256, err = parseSHA256(v.SHA256); err != nil {
		return UploadStatus{}, fmt.Errorf("%w: checksum %w", ErrInvalidUpload, err)
	}
	if err := checkSize(v.Size, maxSize); err != nil {
		return UploadStatus{}, err
	}
	if lifetimeSeconds < minUploadLifetime || lifetimeSeconds > maxUploadLifetime {
		return UploadStatus{}, fmt.Errorf("%w: upload lifetime must be %d to %d seconds", ErrInvalidUpload, minUploadLifetime, maxUploadLifetime)
	}
	v.ID = uuid.NewV7().String()
	u := Upload{Size: v.Size, Object: uuid.NewV7().String()}
	key := objectKey(organisationID, v.ID, FileArchive, u.Object)
	if u.StorageUploadID, err = storage.CreateUpload(ctx, key); err != nil {
		return UploadStatus{}, err
	}
	expiresAt := time.Now().Add(time.Duration(lifetimeSeconds) * time.Second).Truncate(time.Second).UTC()
	if err := repo.CreateVersion(ctx, organisationID, modelID, v, expiresAt, u); err != nil {
		abort(ctx, storage, key, u.StorageUploadID)
		return UploadStatus{}, err
	}
	return UploadStatus{VersionID: v.ID, UploadExpiresAt: expiresAt}, nil
}

func checkSize(size, limit int64) error {
	if size < 1 {
		return fmt.Errorf("%w: size must be at least 1 byte", ErrInvalidUpload)
	}
	if size > limit {
		return fmt.Errorf("%w: larger than %d bytes", ErrTooLarge, limit)
	}
	return nil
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
