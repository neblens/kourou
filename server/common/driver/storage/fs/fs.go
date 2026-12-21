package fs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"uuid"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/telemetry"
)

const (
	objectsDir = "objects"
	uploadsDir = "uploads"
	trashDir   = "trash"
	dirPerm    = 0o700
	filePerm   = 0o600
	copyBuffer = 1 << 20
)

type Dir struct {
	root   *os.Root
	logger log.Logger
}

func Open(_ context.Context, logs log.LoggerProvider, dir string) (*Dir, error) {
	if dir == "" {
		return nil, errors.New("storage directory is empty")
	}
	if info, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return nil, fmt.Errorf("storage directory %q does not exist: create it before starting the services API", dir)
	}
	d, err := OpenReadOnly(logs, dir)
	if err != nil {
		return nil, err
	}
	if err := d.root.RemoveAll(trashDir); err != nil {
		return nil, fmt.Errorf("storage directory %q is not writable: %w", dir, err)
	}
	if err := d.root.Mkdir(trashDir, dirPerm); err != nil {
		return nil, fmt.Errorf("storage directory %q is not writable: %w", dir, err)
	}
	return d, nil
}

func OpenReadOnly(logs log.LoggerProvider, dir string) (*Dir, error) {
	if dir == "" {
		return nil, errors.New("storage directory is empty")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open storage directory: %w", err)
	}
	return &Dir{root: root, logger: logs.Logger("github.com/neblens/kourou/server/common/driver/storage/fs")}, nil
}

func (d *Dir) Close() error { return d.root.Close() }

func (d *Dir) CreateUpload(_ context.Context, _ string) (string, error) {
	id := uuid.NewV7().String()
	if err := d.root.MkdirAll(filepath.Join(uploadsDir, id), dirPerm); err != nil {
		return "", fmt.Errorf("create upload: %w", err)
	}
	return id, nil
}

func (d *Dir) PutPart(ctx context.Context, _, uploadID string, part int, r io.Reader, size int64) (string, error) {
	upload, err := inside(uploadsDir, uploadID)
	if err != nil {
		return "", fmt.Errorf("upload part %d: %w", part, err)
	}
	var etag string
	err = d.writeAtomically(filepath.Join(upload, strconv.Itoa(part)), func(w io.Writer) error {
		sum, err := copyHashed(ctx, w, io.LimitReader(r, size))
		etag = sum
		return err
	})
	if err := d.gone(upload, err); err != nil {
		return "", fmt.Errorf("upload part %d: %w", part, err)
	}
	return etag, nil
}

func (d *Dir) CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error {
	object, err := inside(objectsDir, key)
	if err != nil {
		return fmt.Errorf("complete upload: %w", err)
	}
	upload, err := d.openUpload(uploadID)
	if err != nil {
		return fmt.Errorf("complete upload: %w", err)
	}
	if err := d.root.MkdirAll(filepath.Dir(object), dirPerm); err != nil {
		return fmt.Errorf("complete upload: %w", err)
	}
	err = d.writeAtomically(object, func(w io.Writer) error {
		for i, etag := range etags {
			if err := d.copyPart(ctx, w, upload, i+1, etag); err != nil {
				return err
			}
		}
		_, err := d.openUpload(uploadID)
		return err
	})
	if err != nil {
		return fmt.Errorf("complete upload: %w", err)
	}
	if err := d.discard(upload); err != nil {
		telemetry.Warn(ctx, d.logger, "remove completed upload", attribute.String("upload", uploadID), telemetry.ErrorAttr(err))
	}
	return nil
}

func (d *Dir) AbortUpload(_ context.Context, _, uploadID string) error {
	upload, err := inside(uploadsDir, uploadID)
	if err != nil {
		return fmt.Errorf("abort upload: %w", err)
	}
	if err := d.discard(upload); err != nil {
		return fmt.Errorf("abort upload: %w", err)
	}
	return nil
}

func (d *Dir) Get(_ context.Context, key string, offset int64) (io.ReadCloser, error) {
	object, err := inside(objectsDir, key)
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}
	f, err := d.root.Open(object)
	if errors.Is(err, os.ErrNotExist) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, errors.Join(fmt.Errorf("get object: %w", err), f.Close())
	}
	return f, nil
}

// shortcut: empty parent directories stay behind after a delete.
func (d *Dir) Delete(_ context.Context, keys ...string) error {
	for _, key := range keys {
		object, err := inside(objectsDir, key)
		if err != nil {
			return fmt.Errorf("delete object: %w", err)
		}
		if err := d.root.Remove(object); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("delete object: %w", err)
		}
	}
	return nil
}

func (d *Dir) openUpload(uploadID string) (string, error) {
	upload, err := inside(uploadsDir, uploadID)
	if err != nil {
		return "", err
	}
	_, err = d.root.Stat(upload)
	return upload, d.gone(upload, err)
}

func (d *Dir) gone(upload string, err error) error {
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, statErr := d.root.Stat(upload); errors.Is(statErr, os.ErrNotExist) {
		return model.ErrUploadGone
	}
	return err
}

func (d *Dir) discard(upload string) error {
	trash := filepath.Join(trashDir, uuid.NewV7().String())
	if err := d.root.Rename(upload, trash); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return d.root.RemoveAll(trash)
}

func (d *Dir) copyPart(ctx context.Context, w io.Writer, upload string, part int, etag string) error {
	f, err := d.root.Open(filepath.Join(upload, strconv.Itoa(part)))
	err = d.gone(upload, err)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("part %d missing: %w", part, model.ErrChecksumMismatch)
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	sum, err := copyHashed(ctx, w, f)
	if err != nil {
		return err
	}
	if sum != etag {
		return fmt.Errorf("part %d: %w", part, model.ErrChecksumMismatch)
	}
	return nil
}

// shortcut: a crash mid-write leaves its temporary file behind.
func (d *Dir) writeAtomically(name string, fill func(io.Writer) error) error {
	tmp := name + ".tmp-" + uuid.NewV7().String()
	f, err := d.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		return err
	}
	err = fill(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = d.root.Rename(tmp, name)
	}
	if err != nil {
		if removeErr := d.root.Remove(tmp); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			return errors.Join(err, removeErr)
		}
		return err
	}
	return d.syncParents(name)
}

func (d *Dir) syncParents(name string) error {
	for dir := filepath.Dir(name); ; dir = filepath.Dir(dir) {
		f, err := d.root.Open(dir)
		if err != nil {
			return err
		}
		err = f.Sync()
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if dir == "." {
			return nil
		}
	}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func copyHashed(ctx context.Context, w io.Writer, r io.Reader) (string, error) {
	h := sha256.New()
	_, err := io.CopyBuffer(io.MultiWriter(w, h), ctxReader{ctx, r}, make([]byte, copyBuffer))
	return hex.EncodeToString(h.Sum(nil)), err
}

func inside(dir, name string) (string, error) {
	if name == "" || strings.Contains(name, "..") {
		return "", fmt.Errorf("%q leaves its storage directory", name)
	}
	return filepath.Join(dir, name), nil
}
