package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
)

const fileOwner = "builds f JOIN versions v ON v.id = f.version_id JOIN models m ON m.id = v.model_id AND m.id = $1 AND v.id = $2 AND f.id = $3"

func (r models) PendingFile(ctx context.Context, f model.FileRef) (model.PendingFile, error) {
	rows, err := r.pool.Query(ctx, "SELECT m.organization_id, f.sha256, coalesce(f.object::text, ''), coalesce(f.data_key, ''), f.location, "+fileCanceled+" FROM "+fileOwner, f.ModelID, f.VersionID, f.BuildID)
	if err != nil {
		return model.PendingFile{}, fmt.Errorf("find pending file: %w", err)
	}
	return one[model.PendingFile](rows, model.ErrNotFound)
}

const uploadColumns = "size, object::text, storage_upload_id, received, hash_state, etags"

func (r models) Upload(ctx context.Context, f model.FileRef) (model.Upload, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+uploadColumns+" FROM uploads WHERE id = $1", f.BuildID)
	if err != nil {
		return model.Upload{}, fmt.Errorf("find upload: %w", err)
	}
	u, err := one[model.Upload](rows, model.ErrAlreadyStored)
	if errors.Is(err, model.ErrAlreadyStored) {
		return model.Upload{}, r.refusal(ctx, f, err)
	}
	return u, err
}

func (r models) ClaimChunk(ctx context.Context, f model.FileRef, until, now time.Time) (model.Upload, error) {
	rows, err := r.pool.Query(ctx, "UPDATE uploads SET receiving_until = $2 WHERE id = $1 AND (receiving_until IS NULL OR receiving_until <= $3) RETURNING "+uploadColumns, f.BuildID, until.Truncate(time.Microsecond), now)
	if err != nil {
		return model.Upload{}, fmt.Errorf("claim upload: %w", err)
	}
	u, err := one[model.Upload](rows, pgx.ErrNoRows)
	if !errors.Is(err, pgx.ErrNoRows) {
		return u, err
	}
	var held time.Time
	err = r.pool.QueryRow(ctx, "SELECT coalesce(receiving_until, $2) FROM uploads WHERE id = $1", f.BuildID, now).Scan(&held)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Upload{}, r.refusal(ctx, f, model.ErrAlreadyStored)
	}
	if err != nil {
		return model.Upload{}, fmt.Errorf("find upload claim: %w", err)
	}
	return model.Upload{}, model.ChunkInProgress(held, now)
}

func (r models) ReleaseChunk(ctx context.Context, f model.FileRef, until time.Time) error {
	if _, err := r.pool.Exec(ctx, "UPDATE uploads SET receiving_until = NULL WHERE id = $1 AND receiving_until = $2", f.BuildID, until.Truncate(time.Microsecond)); err != nil {
		return fmt.Errorf("release upload: %w", err)
	}
	return nil
}

func (r models) ExtendChunk(ctx context.Context, f model.FileRef, from, to time.Time) error {
	tag, err := r.pool.Exec(ctx, "UPDATE uploads SET receiving_until = $3 WHERE id = $1 AND receiving_until = $2", f.BuildID, from.Truncate(time.Microsecond), to.Truncate(time.Microsecond))
	if err != nil {
		return fmt.Errorf("extend upload claim: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrChunkInProgress
	}
	return nil
}

func (r models) SaveProgress(ctx context.Context, f model.FileRef, from int64, u model.Upload) error {
	tag, err := r.pool.Exec(ctx, `UPDATE uploads AS u SET storage_upload_id = $3, received = $4, hash_state = coalesce($5::bytea, ''), etags = coalesce($6::text[], '{}')
		FROM builds f WHERE f.id = u.id AND NOT `+fileCanceled+` AND u.id = $1 AND u.received = $2`,
		f.BuildID, from, u.StorageUploadID, u.Received, u.HashState, u.ETags)
	if err != nil {
		return fmt.Errorf("save upload progress: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.refusal(ctx, f, model.ErrWrongOffset)
	}
	return nil
}

func insertUpload(ctx context.Context, tx pgx.Tx, f model.FileRef, u model.Upload) error {
	_, err := tx.Exec(ctx, "INSERT INTO uploads (id, size, object, storage_upload_id) VALUES ($1, $2, $3, $4)", f.BuildID, u.Size, u.Object, u.StorageUploadID)
	if err != nil {
		return fmt.Errorf("insert upload: %w", err)
	}
	return nil
}

func lockStored(ctx context.Context, tx pgx.Tx, organizationID string, f model.FileRef) error {
	locked, err := tx.Exec(ctx, "SELECT 1 FROM "+fileOwner+" WHERE m.organization_id = $4 AND "+fileStored+" FOR UPDATE OF f", f.ModelID, f.VersionID, f.BuildID, organizationID)
	if err != nil {
		return fmt.Errorf("lock file: %w", err)
	}
	if locked.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

type storedFile struct {
	model.Build
	OrganizationID, ModelName, VersionName string
}

func (r models) StoreBuild(ctx context.Context, f model.FileRef, size int64, object string) (model.Build, error) {
	var stored storedFile
	err := r.notifying(ctx, func(tx pgx.Tx) ([]notified, error) {
		rows, err := tx.Query(ctx, `WITH f AS (UPDATE builds AS f SET size = $2, object = $3 FROM versions v JOIN models m ON m.id = v.model_id
				WHERE f.id = $1 AND v.id = f.version_id AND f.size IS NULL AND NOT `+fileCanceled+` RETURNING `+buildColumns+`, m.organization_id::text, m.name, v.name),
			done AS (DELETE FROM uploads u USING f WHERE u.id = f.id)
			SELECT * FROM f`, f.BuildID, size, object)
		if err != nil {
			return nil, fmt.Errorf("store file: %w", err)
		}
		if stored, err = one[storedFile](rows, model.ErrAlreadyStored); err != nil {
			return nil, err
		}
		if err := recordTagStorage(ctx, tx, stored.OrganizationID, f.ModelID, nil); err != nil {
			return nil, err
		}
		b := stored.Build
		return []notified{r.tryNotify(ctx, tx, stored.OrganizationID, subscription.Event{
			Type:    subscription.TypeBuildStored,
			Model:   subscription.Named{ID: f.ModelID, Name: stored.ModelName},
			Version: subscription.Named{ID: f.VersionID, Name: stored.VersionName},
			Build:   subscription.StoredBuild{Build: subscription.Build{ID: b.ID, Runtime: b.Runtime, Quantization: b.Quantization, Size: b.Size}, SHA256: b.SHA256},
		}, nil)}, nil
	})
	if errors.Is(err, model.ErrAlreadyStored) {
		return model.Build{}, r.refusal(ctx, f, err)
	}
	if err != nil {
		return model.Build{}, err
	}
	return stored.Build, nil
}

func (r models) UploadStatus(ctx context.Context, organizationID string, f model.FileRef) (model.UploadStatus, error) {
	s := model.UploadStatus{ID: f.BuildID}
	err := r.pool.QueryRow(ctx, `SELECT CASE WHEN `+fileCanceled+` THEN 'canceled' WHEN `+fileStored+` THEN 'stored' ELSE 'uploading' END, f.upload_expires_at,
			coalesce(f.size, u.size, 0), coalesce(f.size, u.received, 0)
		FROM `+fileOwner+`
		LEFT JOIN uploads u ON u.id = f.id
		WHERE m.organization_id = $4`, f.ModelID, f.VersionID, f.BuildID, organizationID,
	).Scan(&s.State, &s.UploadExpiresAt, &s.Size, &s.Received)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.UploadStatus{}, model.ErrNotFound
	}
	if err != nil {
		return model.UploadStatus{}, fmt.Errorf("find upload status: %w", err)
	}
	return s, nil
}

func (r models) CancelUpload(ctx context.Context, f model.FileRef) error {
	var canceled []notified
	err := r.notifying(ctx, func(tx pgx.Tx) (_ []notified, err error) {
		canceled, err = r.cancel(ctx, tx, subscription.ReasonCanceled, "f.id = $1", f.BuildID)
		return canceled, err
	})
	if err == nil && len(canceled) == 0 {
		return r.refusal(ctx, f, model.ErrAlreadyStored)
	}
	return err
}

func (r models) CancelExpired(ctx context.Context, now time.Time) error {
	rows, err := r.pool.Query(ctx, `SELECT DISTINCT m.organization_id::text FROM builds f JOIN versions v ON v.id = f.version_id JOIN models m ON m.id = v.model_id
		WHERE f.upload_expires_at <= $1 AND `+fileUnfinished, now)
	if err != nil {
		return fmt.Errorf("find expired uploads: %w", err)
	}
	organizations, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("find expired uploads: %w", err)
	}
	var errs []error
	for _, organizationID := range organizations {
		errs = append(errs, r.notifying(ctx, func(tx pgx.Tx) ([]notified, error) {
			return r.cancel(ctx, tx, subscription.ReasonExpired, `f.id IN (SELECT f.id FROM builds f JOIN versions v ON v.id = f.version_id JOIN models m ON m.id = v.model_id
				WHERE m.organization_id = $2 AND f.upload_expires_at <= $1 AND `+fileUnfinished+` FOR UPDATE OF f SKIP LOCKED)`, now, organizationID)
		}))
	}
	return errors.Join(errs...)
}

type canceledUpload struct {
	OrganizationID string
	Event          subscription.Event
}

func (r models) cancel(ctx context.Context, tx pgx.Tx, reason, where string, args ...any) ([]notified, error) {
	rows, err := tx.Query(ctx, `WITH c AS (UPDATE builds AS f SET canceled_at = now(), data_key = NULL WHERE `+where+` AND `+fileUnfinished+` RETURNING id, version_id, runtime, quantization, sha256)
		SELECT m.organization_id::text, m.id::text, m.name, v.id::text, v.name, c.id::text, c.runtime, c.quantization, coalesce(u.size, 0), c.sha256
		FROM c JOIN versions v ON v.id = c.version_id JOIN models m ON m.id = v.model_id LEFT JOIN uploads u ON u.id = c.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("cancel uploads: %w", err)
	}
	canceled, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (canceledUpload, error) {
		c := canceledUpload{Event: subscription.Event{Type: subscription.TypeUploadCanceled, Reason: reason}}
		e, b := &c.Event, &c.Event.Build
		return c, row.Scan(&c.OrganizationID, &e.Model.ID, &e.Model.Name, &e.Version.ID, &e.Version.Name, &b.ID, &b.Runtime, &b.Quantization, &b.Size, &b.SHA256)
	})
	if err != nil {
		return nil, fmt.Errorf("cancel uploads: %w", err)
	}
	if len(canceled) == 0 {
		return nil, nil
	}
	ids := make([]string, len(canceled))
	for i, c := range canceled {
		ids[i] = c.Event.Build.ID
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads WHERE id = ANY($1::uuid[]) FOR UPDATE", ids); err != nil {
		return nil, fmt.Errorf("lock uploads: %w", err)
	}
	if err := enqueuePurges(ctx, tx, "file_id = ANY($1::uuid[])", ids); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM uploads WHERE id = ANY($1::uuid[])", ids); err != nil {
		return nil, fmt.Errorf("release uploads: %w", err)
	}
	notices := make([]notified, len(canceled))
	for i, c := range canceled {
		notices[i] = r.tryNotify(ctx, tx, c.OrganizationID, c.Event, nil)
	}
	return notices, nil
}

func enqueuePurges(ctx context.Context, tx pgx.Tx, filter string, args ...any) error {
	rows, err := tx.Query(ctx, versionFiles+filter, args...)
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Abandoned])
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}
	type owner struct{ organizationID, location string }
	byOwner := map[owner][]model.Abandoned{}
	for _, f := range list {
		o := owner{f.OrganizationID, f.Location}
		byOwner[o] = append(byOwner[o], f)
	}
	for o, group := range byOwner {
		for batch := range slices.Chunk(group, purgeBatchSize) {
			payload, err := json.Marshal(batch)
			if err != nil {
				return fmt.Errorf("encode files to purge: %w", err)
			}
			if _, err := enqueue(ctx, tx, o.organizationID, model.KindPurgeFiles, payload); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r models) refusal(ctx context.Context, f model.FileRef, otherwise error) error {
	var canceled bool
	err := r.pool.QueryRow(ctx, "SELECT "+fileCanceled+" FROM builds f WHERE f.id = $1", f.BuildID).Scan(&canceled)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find upload state: %w", err)
	}
	if canceled {
		return model.ErrCanceled
	}
	return otherwise
}
