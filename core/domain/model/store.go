package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"
)

const (
	DefaultUploadLifetime = int64(24 * time.Hour / time.Second)
	minUploadLifetime     = int64(time.Hour / time.Second)
	maxUploadLifetime     = int64(30 * 24 * time.Hour / time.Second)
	DefaultLinkLifetime   = int64(time.Hour / time.Second)
	minLinkLifetime       = int64(time.Minute / time.Second)
	maxLinkLifetime       = int64(24 * time.Hour / time.Second)
)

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
