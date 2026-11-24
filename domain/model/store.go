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

type Caps struct {
	Config  int64
	Weights int64
}

func StartUpload(ctx context.Context, repo Repository, storage Storage, organisationID, modelID string, v Version, caps Caps, lifetimeSeconds int64) (UploadStatus, error) {
	if !validID(modelID) {
		return UploadStatus{}, ErrNotFound
	}
	var err error
	if v.ConfigSHA256, err = parseSHA256(v.ConfigSHA256); err != nil {
		return UploadStatus{}, fmt.Errorf("%w: config checksum %w", ErrInvalidUpload, err)
	}
	if v.WeightsSHA256, err = parseSHA256(v.WeightsSHA256); err != nil {
		return UploadStatus{}, fmt.Errorf("%w: weights checksum %w", ErrInvalidUpload, err)
	}
	if err := checkSize(FileConfig, v.ConfigSize, caps.Config); err != nil {
		return UploadStatus{}, err
	}
	if err := checkSize(FileWeights, v.WeightsSize, caps.Weights); err != nil {
		return UploadStatus{}, err
	}
	if lifetimeSeconds < minUploadLifetime || lifetimeSeconds > maxUploadLifetime {
		return UploadStatus{}, fmt.Errorf("%w: upload lifetime must be %d to %d seconds", ErrInvalidUpload, minUploadLifetime, maxUploadLifetime)
	}
	v.ID = uuid.NewV7().String()
	uploads, err := createUploads(ctx, storage, organisationID, v)
	if err != nil {
		return UploadStatus{}, err
	}
	expiresAt := time.Now().Add(time.Duration(lifetimeSeconds) * time.Second).Truncate(time.Second).UTC()
	if err := repo.CreateVersion(ctx, organisationID, modelID, v, expiresAt, uploads); err != nil {
		abortAll(ctx, storage, organisationID, v.ID, uploads)
		return UploadStatus{}, err
	}
	return UploadStatus{VersionID: v.ID, UploadExpiresAt: expiresAt}, nil
}

func checkSize(file string, size, limit int64) error {
	if size < 1 {
		return fmt.Errorf("%w: %s size must be at least 1 byte", ErrInvalidUpload, file)
	}
	if size > limit {
		return fmt.Errorf("%s: %w: larger than %d bytes", file, ErrTooLarge, limit)
	}
	return nil
}

func createUploads(ctx context.Context, storage Storage, organisationID string, v Version) ([]Upload, error) {
	var uploads []Upload
	for _, file := range []string{FileConfig, FileWeights} {
		size, _, _ := v.file(file)
		object := uuid.NewV7().String()
		uploadID, err := storage.CreateUpload(ctx, objectKey(organisationID, v.ID, file, object))
		if err != nil {
			abortAll(ctx, storage, organisationID, v.ID, uploads)
			return nil, err
		}
		uploads = append(uploads, Upload{File: file, Size: size, Object: object, StorageUploadID: uploadID})
	}
	return uploads, nil
}

func abortAll(ctx context.Context, storage Storage, organisationID, versionID string, uploads []Upload) {
	for _, u := range uploads {
		abort(ctx, storage, objectKey(organisationID, versionID, u.File, u.Object), u.StorageUploadID)
	}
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
