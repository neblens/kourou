package model

import (
	"context"
	"errors"
	"io"

	"github.com/neblens/kourou/core/encryption"
)

var errNoMasterKey = errors.New("encrypted with the master key but no master key is configured")

var ErrUnreadable = errors.New("the key service cannot read this value")

type Keys interface {
	NewDataKey(ctx context.Context) (string, error)
	Wrap(ctx context.Context, plain []byte) (string, error)
	Unwrap(ctx context.Context, wrapped string) ([]byte, error)
	Rewrap(ctx context.Context, wrapped string) (string, error)
}

func Unwrap(ctx context.Context, keys Keys, wrapped string) ([]byte, error) {
	if wrapped == "" {
		return nil, nil
	}
	if keys == nil {
		return nil, errNoMasterKey
	}
	return keys.Unwrap(ctx, wrapped)
}

func sealed(plain io.Reader, size int64, dataKey []byte, firstSegment int64, final bool) (io.Reader, int64, error) {
	if dataKey == nil {
		return plain, size, nil
	}
	r, err := encryption.Encrypt(plain, dataKey, firstSegment, size, final)
	return r, encryption.EncryptedLen(size), err
}

func opened(ctx context.Context, storage FileReader, key string, dataKey []byte, offset, size int64) (io.ReadCloser, error) {
	if dataKey == nil {
		return storage.Get(ctx, key, offset)
	}
	stored, err := storage.Get(ctx, key, encryption.EncryptedOffset(offset))
	if err != nil {
		return nil, err
	}
	plain, err := encryption.Decrypt(stored, dataKey, offset, size)
	if err != nil {
		return nil, errors.Join(err, stored.Close())
	}
	return struct {
		io.Reader
		io.Closer
	}{plain, stored}, nil
}
