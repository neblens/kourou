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
	Tags      map[string]string
	object    *storedObject
}

type BuildReader interface {
	Build(ctx context.Context, organizationID string, f FileRef) (Build, error)
}

type TaggedBuild struct {
	Build
	Tags map[string]string
}

type TaggedBuildReader interface {
	TaggedBuild(ctx context.Context, organizationID string, f FileRef) (TaggedBuild, error)
}

type FileReader interface {
	Get(ctx context.Context, key string, offset int64) (io.ReadCloser, error)
}

type storedObject struct {
	ctx       context.Context
	storageAt Resolver[FileReader]
	location  string
	key       string
	dataKey   []byte
	size      int64
	offset    int64
	body      io.ReadCloser
	at        int64
}

func Open(ctx context.Context, repo TaggedBuildReader, storageAt Resolver[FileReader], keys Keys, organizationID string, f FileRef) (Download, error) {
	if !f.valid() {
		return Download{}, ErrNotFound
	}
	b, err := repo.TaggedBuild(ctx, organizationID, f)
	if err != nil {
		return Download{}, err
	}
	dataKey, err := Unwrap(ctx, keys, b.DataKey)
	if err != nil {
		return Download{}, err
	}
	object := &storedObject{ctx: ctx, storageAt: storageAt, location: b.Location, key: f.objectKey(organizationID, b.Object), dataKey: dataKey, size: b.Size}
	return Download{Body: object, SHA256: b.SHA256, CreatedAt: b.CreatedAt, Tags: b.Tags, object: object}, nil
}

func CheckDownloadLink(ctx context.Context, repo Repository, organizationID string, f FileRef, lifetimeSeconds int64) error {
	if !f.valid() {
		return ErrNotFound
	}
	if lifetimeSeconds < minLinkLifetime || lifetimeSeconds > maxLinkLifetime {
		return fmt.Errorf("%w: link lifetime must be %d to %d seconds", ErrInvalidLifetime, minLinkLifetime, maxLinkLifetime)
	}
	_, err := repo.Build(ctx, organizationID, f)
	return err
}

func (d Download) Open() error {
	return d.object.open()
}

func (o *storedObject) open() error {
	if o.body != nil && o.at == o.offset {
		return nil
	}
	if err := o.Close(); err != nil {
		return err
	}
	storage, err := o.storageAt(o.ctx, o.location)
	if err != nil {
		return err
	}
	body, err := opened(o.ctx, storage, o.key, o.dataKey, o.offset, o.size)
	if err != nil {
		return err
	}
	o.body, o.at = body, o.offset
	return nil
}

func (o *storedObject) Read(p []byte) (int, error) {
	if err := o.open(); err != nil {
		return 0, err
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
