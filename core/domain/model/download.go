package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

type Download struct {
	Body      io.ReadSeekCloser
	SHA256    string
	CreatedAt time.Time
}

type storedObject struct {
	ctx     context.Context
	storage Storage
	key     string
	size    int64
	offset  int64
	body    io.ReadCloser
	at      int64
}

func Open(ctx context.Context, repo Repository, storage Storage, organisationID string, f FileRef, allow func(Build) error) (Download, error) {
	if !f.valid() {
		return Download{}, ErrNotFound
	}
	b, err := repo.Build(ctx, organisationID, f)
	if err != nil {
		return Download{}, err
	}
	if err := allow(b); err != nil {
		return Download{}, err
	}
	key := f.objectKey(organisationID, b.Object)
	body, err := storage.Get(ctx, key, 0)
	if err != nil {
		return Download{}, err
	}
	object := &storedObject{ctx: ctx, storage: storage, key: key, size: b.Size, body: body}
	return Download{Body: object, SHA256: b.SHA256, CreatedAt: b.CreatedAt}, nil
}

func CheckDownloadLink(ctx context.Context, repo Repository, organisationID string, f FileRef, lifetimeSeconds int64) error {
	if !f.valid() {
		return ErrNotFound
	}
	if lifetimeSeconds < minLinkLifetime || lifetimeSeconds > maxLinkLifetime {
		return fmt.Errorf("%w: link lifetime must be %d to %d seconds", ErrInvalidLifetime, minLinkLifetime, maxLinkLifetime)
	}
	_, err := repo.Build(ctx, organisationID, f)
	return err
}

func (o *storedObject) Read(p []byte) (int, error) {
	if o.body == nil || o.at != o.offset {
		if err := o.Close(); err != nil {
			return 0, err
		}
		body, err := o.storage.Get(o.ctx, o.key, o.offset)
		if err != nil {
			return 0, err
		}
		o.body, o.at = body, o.offset
	}
	n, err := o.body.Read(p)
	o.offset += int64(n)
	o.at = o.offset
	return n, err
}

func (o *storedObject) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += o.offset
	case io.SeekEnd:
		offset += o.size
	case io.SeekStart:
	default:
		return 0, errors.New("seek: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("seek: negative position")
	}
	o.offset = offset
	return offset, nil
}

func (o *storedObject) Close() error {
	if o.body == nil {
		return nil
	}
	err := o.body.Close()
	o.body = nil
	return err
}
