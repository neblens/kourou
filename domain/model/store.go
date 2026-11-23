package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"uuid"
)

const (
	MaxConfigSize  = 1 << 20
	MaxWeightsSize = 2 << 30
)

var maxSize = map[string]int64{FileConfig: MaxConfigSize, FileWeights: MaxWeightsSize}

func StartUpload(ctx context.Context, repo Repository, organisationID, modelID string, v Version) (Version, error) {
	if !validID(modelID) {
		return Version{}, ErrNotFound
	}
	var err error
	if v.ConfigSHA256, err = parseSHA256(v.ConfigSHA256); err != nil {
		return Version{}, fmt.Errorf("%w: config checksum %w", ErrInvalidUpload, err)
	}
	if v.WeightsSHA256, err = parseSHA256(v.WeightsSHA256); err != nil {
		return Version{}, fmt.Errorf("%w: weights checksum %w", ErrInvalidUpload, err)
	}
	return repo.CreateVersion(ctx, organisationID, modelID, v)
}

func ReceiveFile(ctx context.Context, repo Repository, storage Storage, modelID, versionID, file string, body io.Reader) (Version, bool, error) {
	limit, known := maxSize[file]
	if !known || !validID(modelID) || !validID(versionID) {
		return Version{}, false, ErrNotFound
	}
	pending, err := repo.PendingVersion(ctx, modelID, versionID)
	if err != nil {
		return Version{}, false, err
	}
	_, want, stored := pending.file(file)
	if stored != "" {
		return Version{}, false, ErrAlreadyStored
	}
	object := uuid.New().String()
	key := objectKey(pending.OrganisationID, pending.ID, file, object)

	// shortcut: a crash before the claim, a failed discard, or a link expiring before both files arrive leaves orphan objects and a pending version hidden from every list, cleaned up once the Resumable uploads card lands.
	size, sum, err := put(ctx, storage, key, body, limit)
	if err == nil && sum != want {
		err = ErrChecksumMismatch
	}
	var v Version
	if err == nil {
		v, err = repo.StoreFile(ctx, pending.ID, file, size, object)
	}
	if err != nil {
		discard(ctx, storage, key)
		return Version{}, false, fmt.Errorf("%s: %w", file, err)
	}
	return v, v.stored(), nil
}

func put(ctx context.Context, storage Storage, key string, body io.Reader, limit int64) (int64, string, error) {
	hash := sha256.New()
	capped := &cappedReader{r: io.TeeReader(body, hash), limit: limit, remaining: limit}
	err := storage.Put(ctx, key, capped)
	if capped.err != nil {
		return 0, "", capped.err
	}
	if err != nil {
		return 0, "", err
	}
	return limit - capped.remaining, hex.EncodeToString(hash.Sum(nil)), nil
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

func discard(ctx context.Context, storage Storage, key string) {
	if err := storage.Delete(context.WithoutCancel(ctx), key); err != nil {
		slog.Error("discard upload", "key", key, "error", err)
	}
}
