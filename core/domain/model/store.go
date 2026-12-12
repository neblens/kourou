package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/telemetry"
)

const (
	scope = "github.com/neblens/kourou/core/domain/model"

	DefaultUploadLifetime = int64(24 * time.Hour / time.Second)
	minUploadLifetime     = int64(time.Hour / time.Second)
	maxUploadLifetime     = int64(30 * 24 * time.Hour / time.Second)
	DefaultLinkLifetime   = int64(time.Hour / time.Second)
	minLinkLifetime       = int64(time.Minute / time.Second)
	maxLinkLifetime       = int64(24 * time.Hour / time.Second)
)

func abort(ctx context.Context, logs log.LoggerProvider, storage Storage, key, uploadID string) {
	if err := storage.AbortUpload(context.WithoutCancel(ctx), key, uploadID); err != nil {
		telemetry.Error(ctx, logs.Logger(scope), "abort upload", attribute.String("key", key), telemetry.ErrorAttr(err))
	}
}

func discard(ctx context.Context, logs log.LoggerProvider, storage Storage, key string) {
	if err := storage.Delete(context.WithoutCancel(ctx), key); err != nil {
		telemetry.Error(ctx, logs.Logger(scope), "delete canceled upload", attribute.String("key", key), telemetry.ErrorAttr(err))
	}
}

func release(ctx context.Context, logs log.LoggerProvider, repo Repository, f FileRef, until time.Time) {
	if err := repo.ReleaseChunk(context.WithoutCancel(ctx), f, until); err != nil {
		telemetry.Error(ctx, logs.Logger(scope), "release chunk", attribute.String("build", f.BuildID), telemetry.ErrorAttr(err))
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
