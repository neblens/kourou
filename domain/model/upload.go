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
)

const (
	StateUploading = "uploading"
	StateStored    = "stored"
	StateCancelled = "cancelled"

	minChunkSize      = 5 << 20
	maxChunkSize      = 5 << 30
	maxNonFinalChunks = 9_999
)

var errRestarted = fmt.Errorf("%w: next expected byte is 0", ErrWrongOffset)

type Upload struct {
	File            string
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

type Progress struct {
	Size     int64 `json:"size"`
	Received int64 `json:"received"`
	Ready    bool  `json:"-"`
}

type UploadStatus struct {
	VersionID       string    `json:"id"`
	State           string    `json:"state"`
	UploadExpiresAt time.Time `json:"upload_expires_at"`
	Config          Progress  `json:"config"`
	Weights         Progress  `json:"weights"`
}

type Abandoned struct {
	OrganisationID  string
	VersionID       string
	File            string
	Object          string
	StorageUploadID string
}

type Receipt struct {
	Received int64
	Stored   bool
	Version  Version
}

func ReceiveRange(ctx context.Context, repo Repository, storage Storage, modelID, versionID, file string, chunk Range, body io.Reader) (Receipt, error) {
	if (file != FileConfig && file != FileWeights) || !validID(modelID) || !validID(versionID) {
		return Receipt{}, ErrNotFound
	}
	pending, err := repo.PendingVersion(ctx, modelID, versionID)
	if err != nil {
		return Receipt{}, err
	}
	if pending.Cancelled {
		return Receipt{}, ErrCancelled
	}
	receipt, err := receive(ctx, repo, storage, pending, file, chunk, body)
	if errors.Is(err, ErrCancelled) {
		return Receipt{}, ErrCancelled
	}
	if err != nil {
		return Receipt{}, fmt.Errorf("%s: %w", file, err)
	}
	return receipt, nil
}

func receive(ctx context.Context, repo Repository, storage Storage, pending PendingVersion, file string, chunk Range, body io.Reader) (Receipt, error) {
	_, want, stored := pending.file(file)
	if stored != "" {
		return Receipt{}, ErrAlreadyStored
	}
	before, err := repo.Upload(ctx, pending.ID, file)
	if err != nil {
		return Receipt{}, err
	}
	if before.Received == before.Size {
		return store(ctx, repo, pending.ID, before)
	}
	if err := checkChunk(before, chunk); err != nil {
		return Receipt{}, err
	}
	key := objectKey(pending.OrganisationID, pending.ID, file, before.Object)
	after, sum, err := putChunk(ctx, storage, key, before, chunk.Len(), body)
	if errors.Is(err, ErrUploadGone) {
		return Receipt{}, restart(ctx, repo, storage, pending.ID, key, before, errRestarted)
	}
	if err != nil {
		return Receipt{}, err
	}
	if after.Received < after.Size {
		if err := saveProgress(ctx, repo, pending.ID, before.Received, after); err != nil {
			return Receipt{}, err
		}
		return Receipt{Received: after.Received}, nil
	}
	if sum != want {
		return Receipt{}, restart(ctx, repo, storage, pending.ID, key, before, ErrChecksumMismatch)
	}
	return finish(ctx, repo, storage, pending.ID, key, before, after)
}

func checkChunk(u Upload, chunk Range) error {
	if chunk.Total != u.Size {
		return fmt.Errorf("%w: total must be the declared size %d", ErrInvalidUpload, u.Size)
	}
	if chunk.Start != u.Received {
		return fmt.Errorf("%w: next expected byte is %d", ErrWrongOffset, u.Received)
	}
	floor := max(minChunkSize, (u.Size+maxNonFinalChunks-1)/maxNonFinalChunks)
	if chunk.Len() > maxChunkSize || (chunk.End+1 < chunk.Total && chunk.Len() < floor) {
		return fmt.Errorf("%w: a chunk must be at most %d bytes, and at least %d unless it ends the file", ErrInvalidUpload, maxChunkSize, floor)
	}
	return nil
}

func putChunk(ctx context.Context, storage Storage, key string, before Upload, size int64, body io.Reader) (Upload, string, error) {
	hash := sha256.New()
	if len(before.HashState) > 0 {
		if err := hash.(encoding.BinaryUnmarshaler).UnmarshalBinary(before.HashState); err != nil {
			return Upload{}, "", fmt.Errorf("restore hash: %w", err)
		}
	}
	capped := &cappedReader{r: io.TeeReader(body, hash), limit: size, remaining: size}
	etag, err := storage.PutPart(ctx, key, before.StorageUploadID, len(before.ETags)+1, capped, size)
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

func finish(ctx context.Context, repo Repository, storage Storage, versionID, key string, before, after Upload) (Receipt, error) {
	err := storage.CompleteUpload(ctx, key, after.StorageUploadID, after.ETags)
	if errors.Is(err, ErrChecksumMismatch) {
		return Receipt{}, restart(ctx, repo, storage, versionID, key, before, ErrChecksumMismatch)
	}
	if errors.Is(err, ErrUploadGone) {
		return Receipt{}, restart(ctx, repo, storage, versionID, key, before, errRestarted)
	}
	if err != nil {
		return Receipt{}, err
	}
	if err := saveProgress(ctx, repo, versionID, before.Received, after); err != nil {
		return Receipt{}, err
	}
	return store(ctx, repo, versionID, after)
}

func store(ctx context.Context, repo Repository, versionID string, done Upload) (Receipt, error) {
	v, err := repo.StoreFile(ctx, versionID, done.File, done.Size, done.Object)
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Received: done.Size, Stored: v.stored(), Version: v}, nil
}

func saveProgress(ctx context.Context, repo Repository, versionID string, from int64, u Upload) error {
	err := repo.SaveProgress(ctx, versionID, from, u)
	if !errors.Is(err, ErrWrongOffset) {
		return err
	}
	current, err := repo.Upload(ctx, versionID, u.File)
	if errors.Is(err, ErrNotFound) {
		return ErrAlreadyStored
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: next expected byte is %d", ErrWrongOffset, current.Received)
}

func restart(ctx context.Context, repo Repository, storage Storage, versionID, key string, current Upload, then error) error {
	uploadID, err := storage.CreateUpload(ctx, key)
	if err != nil {
		return err
	}
	fresh := Upload{File: current.File, Size: current.Size, Object: current.Object, StorageUploadID: uploadID}
	if err := saveProgress(ctx, repo, versionID, current.Received, fresh); err != nil {
		abort(ctx, storage, key, uploadID)
		return err
	}
	abort(ctx, storage, key, current.StorageUploadID)
	return then
}

func UploadState(ctx context.Context, repo Repository, organisationID, modelID, versionID string) (UploadStatus, error) {
	if !validID(modelID) || !validID(versionID) {
		return UploadStatus{}, ErrNotFound
	}
	s, err := repo.UploadStatus(ctx, organisationID, modelID, versionID)
	if err != nil {
		return UploadStatus{}, err
	}
	if s.State == StateUploading && (s.Config.Ready || s.Weights.Ready) {
		if err := storeReceived(ctx, repo, versionID, s); err != nil {
			return UploadStatus{}, err
		}
		if s, err = repo.UploadStatus(ctx, organisationID, modelID, versionID); err != nil {
			return UploadStatus{}, err
		}
	}
	if s.State == StateCancelled {
		return UploadStatus{}, ErrCancelled
	}
	return s, nil
}

func storeReceived(ctx context.Context, repo Repository, versionID string, s UploadStatus) error {
	for file, p := range map[string]Progress{FileConfig: s.Config, FileWeights: s.Weights} {
		if !p.Ready {
			continue
		}
		u, err := repo.Upload(ctx, versionID, file)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := store(ctx, repo, versionID, u); err != nil && !errors.Is(err, ErrAlreadyStored) {
			return err
		}
	}
	return nil
}

func Cancel(ctx context.Context, repo Repository, storage Storage, organisationID, modelID, versionID string) error {
	s, err := UploadState(ctx, repo, organisationID, modelID, versionID)
	if err != nil {
		return err
	}
	if s.State == StateStored {
		return ErrAlreadyStored
	}
	abandoned, err := repo.CancelVersion(ctx, s.VersionID)
	if err != nil {
		return err
	}
	return release(ctx, repo, storage, abandoned)
}

func Sweep(ctx context.Context, repo Repository, storage Storage, now time.Time) error {
	abandoned, err := repo.CancelExpired(ctx, now)
	if err != nil {
		return err
	}
	return release(ctx, repo, storage, abandoned)
}

// shortcut: a chunk still in flight when its upload is aborted can leave one orphan part in storage, expire stale multipart uploads with a bucket lifecycle rule once that cost shows.
func release(ctx context.Context, repo Repository, storage Storage, abandoned []Abandoned) error {
	released := map[string]bool{}
	var errs []error
	for _, a := range abandoned {
		err := discardAbandoned(ctx, storage, a)
		ok, seen := released[a.VersionID]
		released[a.VersionID] = (ok || !seen) && err == nil
		if err != nil {
			errs = append(errs, err)
		}
	}
	for versionID, ok := range released {
		if ok {
			errs = append(errs, repo.ReleaseFiles(ctx, versionID))
		}
	}
	return errors.Join(errs...)
}

func discardAbandoned(ctx context.Context, storage Storage, a Abandoned) error {
	key := objectKey(a.OrganisationID, a.VersionID, a.File, a.Object)
	if a.StorageUploadID != "" {
		if err := storage.AbortUpload(ctx, key, a.StorageUploadID); err != nil {
			return err
		}
	}
	return storage.Delete(ctx, key)
}
