package model

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/encryption"
)

const (
	StateUploading = "uploading"
	StateStored    = "stored"
	StateCanceled  = "canceled"

	minChunkSize      = 5 << 20
	maxChunkSize      = 4 << 30
	chunkUnit         = encryption.SegmentSize
	maxNonFinalChunks = 9_999

	chunkGrace         = time.Minute
	minChunkRate       = 64 << 10
	minAssemblyRate    = 16 << 20
	maxChunkRetryAfter = 10 * time.Second
)

var errRestarted = fmt.Errorf("%w: next expected byte is 0", ErrWrongOffset)

type Upload struct {
	Size            int64
	Object          string
	StorageUploadID string
	Received        int64
	HashState       []byte
	ETags           []string
}

type Range struct {
	Start int64
	End   int64
	Total int64
}

func (r Range) Len() int64 {
	return r.End - r.Start + 1
}

func (r Range) final() bool {
	return r.End+1 == r.Total
}

type UploadStatus struct {
	ID              string    `json:"id"`
	State           string    `json:"state"`
	UploadExpiresAt time.Time `json:"upload_expires_at"`
	Size            int64     `json:"size"`
	Received        int64     `json:"received"`
	File            FileRef   `json:"-"`
}

type Abandoned struct {
	OrganizationID  string `json:"-"`
	VersionID       string `json:"version_id"`
	Object          string `json:"object"`
	StorageUploadID string `json:"storage_upload_id"`
	Location        string `json:"location,omitempty"`
}

type Receipt struct {
	Received int64
	Stored   *Build
}

type ChunkInProgressError struct {
	Wait time.Duration
}

func (e *ChunkInProgressError) Error() string { return ErrChunkInProgress.Error() }

func (e *ChunkInProgressError) Unwrap() error { return ErrChunkInProgress }

func (e *ChunkInProgressError) RetryAfter() time.Duration { return e.Wait }

func ChunkInProgress(until, now time.Time) error {
	return &ChunkInProgressError{Wait: min(until.Sub(now), maxChunkRetryAfter)}
}

func ChunkDeadline(now time.Time, length int64) time.Time {
	return now.Add(chunkGrace + time.Duration(min(length, maxChunkSize))*time.Second/minChunkRate)
}

func ReceiveRange(ctx context.Context, logs log.LoggerProvider, repo Repository, storageAt Resolver[Storage], keys Keys, f FileRef, chunk Range, until time.Time, body io.Reader) (Receipt, error) {
	if !f.valid() {
		return Receipt{}, ErrNotFound
	}
	pending, err := repo.PendingFile(ctx, f)
	if err != nil {
		return Receipt{}, err
	}
	if pending.Canceled {
		return Receipt{}, ErrCanceled
	}
	if pending.stored() {
		return Receipt{}, ErrAlreadyStored
	}
	before, err := repo.ClaimChunk(ctx, f, until, time.Now())
	if err != nil {
		return Receipt{}, err
	}
	defer func() { release(ctx, logs, repo, f, until) }()
	if before.Received == before.Size {
		return store(ctx, repo, f, before)
	}
	if err := checkChunk(before, chunk); err != nil {
		return Receipt{}, err
	}
	dataKey, err := Unwrap(ctx, keys, pending.DataKey)
	if err != nil {
		return Receipt{}, err
	}
	storage, err := storageAt(ctx, pending.Location)
	if err != nil {
		return Receipt{}, err
	}
	key := f.objectKey(pending.OrganizationID, before.Object)
	after, sum, err := putChunk(ctx, storage, key, before, chunk, dataKey, body)
	if errors.Is(err, ErrUploadGone) {
		return Receipt{}, restart(ctx, logs, repo, storage, f, key, before, errRestarted)
	}
	if err != nil {
		return Receipt{}, err
	}
	if after.Received < after.Size {
		if err := saveProgress(ctx, repo, f, before.Received, after); err != nil {
			return Receipt{}, err
		}
		return Receipt{Received: after.Received}, nil
	}
	if sum != pending.SHA256 {
		return Receipt{}, restart(ctx, logs, repo, storage, f, key, before, ErrChecksumMismatch)
	}
	if until, err = holdForAssembly(ctx, repo, f, until, after.Size); err != nil {
		return Receipt{}, err
	}
	return finish(ctx, logs, repo, storage, f, key, before, after, until)
}

func holdForAssembly(ctx context.Context, repo Repository, f FileRef, until time.Time, size int64) (time.Time, error) {
	longer := time.Now().Add(chunkGrace + time.Duration(size/minAssemblyRate)*time.Second)
	if !longer.After(until) {
		return until, nil
	}
	if err := repo.ExtendChunk(ctx, f, until, longer); err != nil {
		return until, err
	}
	return longer, nil
}

func ChunkFloor(total int64) int64 {
	floor := max(minChunkSize, (total+maxNonFinalChunks-1)/maxNonFinalChunks)
	return (floor + chunkUnit - 1) / chunkUnit * chunkUnit
}

func checkChunk(u Upload, chunk Range) error {
	if chunk.Total != u.Size {
		return fmt.Errorf("%w: total must be the declared size %d", ErrInvalidUpload, u.Size)
	}
	if chunk.Start != u.Received {
		return fmt.Errorf("%w: next expected byte is %d", ErrWrongOffset, u.Received)
	}
	floor := ChunkFloor(u.Size)
	if chunk.Len() > maxChunkSize || (!chunk.final() && (chunk.Len() < floor || chunk.Len()%chunkUnit != 0)) {
		return fmt.Errorf("%w: a chunk must be at most %d bytes, and at least %d and a multiple of %d unless it ends the file", ErrInvalidUpload, maxChunkSize, floor, chunkUnit)
	}
	return nil
}

func putChunk(ctx context.Context, storage Storage, key string, before Upload, chunk Range, dataKey []byte, body io.Reader) (Upload, string, error) {
	hash := sha256.New()
	if len(before.HashState) > 0 {
		if err := hash.(encoding.BinaryUnmarshaler).UnmarshalBinary(before.HashState); err != nil {
			return Upload{}, "", fmt.Errorf("restore hash: %w", err)
		}
	}
	size := chunk.Len()
	capped := &cappedReader{r: io.TeeReader(body, hash), limit: size, remaining: size}
	part, partSize, err := sealed(capped, chunk, dataKey)
	if err != nil {
		return Upload{}, "", err
	}
	etag, err := storage.PutPart(ctx, key, before.StorageUploadID, len(before.ETags)+1, part, partSize)
	if capped.err != nil {
		return Upload{}, "", capped.err
	}
	if err != nil {
		return Upload{}, "", err
	}
	state, err := hash.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return Upload{}, "", fmt.Errorf("save hash: %w", err)
	}
	after := before
	after.Received += size
	after.HashState = state
	after.ETags = append(slices.Clone(before.ETags), etag)
	return after, hex.EncodeToString(hash.Sum(nil)), nil
}

func finish(ctx context.Context, logs log.LoggerProvider, repo Repository, storage Storage, f FileRef, key string, before, after Upload, until time.Time) (Receipt, error) {
	held, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	err := storage.CompleteUpload(held, key, after.StorageUploadID, after.ETags)
	if errors.Is(err, ErrChecksumMismatch) {
		return Receipt{}, restart(ctx, logs, repo, storage, f, key, before, ErrChecksumMismatch)
	}
	if errors.Is(err, ErrUploadGone) {
		return Receipt{}, restart(ctx, logs, repo, storage, f, key, before, errRestarted)
	}
	if err != nil {
		return Receipt{}, err
	}
	ctx = context.WithoutCancel(ctx)
	err = saveProgress(ctx, repo, f, before.Received, after)
	var receipt Receipt
	if err == nil {
		receipt, err = store(ctx, repo, f, after)
	}
	if errors.Is(err, ErrCanceled) {
		discard(ctx, logs, storage, key)
	}
	return receipt, err
}

func store(ctx context.Context, repo Repository, f FileRef, done Upload) (Receipt, error) {
	stored, err := repo.StoreBuild(ctx, f, done.Size, done.Object)
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Received: done.Size, Stored: &stored}, nil
}

func saveProgress(ctx context.Context, repo Repository, f FileRef, from int64, u Upload) error {
	err := repo.SaveProgress(ctx, f, from, u)
	if !errors.Is(err, ErrWrongOffset) {
		return err
	}
	current, err := repo.Upload(ctx, f)
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: next expected byte is %d", ErrWrongOffset, current.Received)
}

func restart(ctx context.Context, logs log.LoggerProvider, repo Repository, storage Storage, f FileRef, key string, current Upload, then error) error {
	uploadID, err := storage.CreateUpload(ctx, key)
	if err != nil {
		return err
	}
	fresh := Upload{Size: current.Size, Object: current.Object, StorageUploadID: uploadID}
	if err := saveProgress(ctx, repo, f, current.Received, fresh); err != nil {
		abort(ctx, logs, storage, key, uploadID)
		return err
	}
	abort(ctx, logs, storage, key, current.StorageUploadID)
	return then
}

func UploadState(ctx context.Context, repo Repository, organizationID string, f FileRef) (UploadStatus, error) {
	if !f.valid() {
		return UploadStatus{}, ErrNotFound
	}
	s, err := repo.UploadStatus(ctx, organizationID, f)
	if err != nil {
		return UploadStatus{}, err
	}
	if s.State == StateUploading && s.Size > 0 && s.Received == s.Size {
		if err := storeReceived(ctx, repo, f); err != nil {
			return UploadStatus{}, err
		}
		if s, err = repo.UploadStatus(ctx, organizationID, f); err != nil {
			return UploadStatus{}, err
		}
	}
	if s.State == StateCanceled {
		return UploadStatus{}, ErrCanceled
	}
	s.File = f
	return s, nil
}

func storeReceived(ctx context.Context, repo Repository, f FileRef) error {
	u, err := repo.Upload(ctx, f)
	if errors.Is(err, ErrAlreadyStored) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := store(ctx, repo, f, u); err != nil && !errors.Is(err, ErrAlreadyStored) {
		return err
	}
	return nil
}

func Cancel(ctx context.Context, repo Repository, organizationID string, f FileRef) error {
	s, err := UploadState(ctx, repo, organizationID, f)
	if err != nil {
		return err
	}
	if s.State == StateStored {
		return ErrAlreadyStored
	}
	return repo.CancelUpload(ctx, f)
}
