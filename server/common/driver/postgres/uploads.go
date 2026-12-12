package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
)

const fileOwner = "builds f JOIN versions v ON v.id = f.version_id JOIN models m ON m.id = v.model_id AND m.id = $1 AND v.id = $2 AND f.id = $3"

func (r models) PendingFile(ctx context.Context, f model.FileRef) (model.PendingFile, error) {
	rows, err := r.pool.Query(ctx, "SELECT m.organization_id, f.sha256, coalesce(f.object::text, ''), "+fileCanceled+" FROM "+fileOwner, f.ModelID, f.VersionID, f.BuildID)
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

func (r models) StoreBuild(ctx context.Context, f model.FileRef, size int64, object string) (model.Build, error) {
	var stored model.Build
	var capped []string
	var notifyErr error
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH f AS (UPDATE builds AS f SET size = $2, object = $3
				WHERE f.id = $1 AND f.size IS NULL AND NOT `+fileCanceled+` RETURNING `+buildColumns+`),
			done AS (DELETE FROM uploads u USING f WHERE u.id = f.id)
			SELECT * FROM f`, f.BuildID, size, object)
		if err != nil {
			return fmt.Errorf("store file: %w", err)
		}
		if stored, err = one[model.Build](rows, model.ErrAlreadyStored); err != nil {
			return err
		}
		capped, notifyErr = tryNotifyStored(ctx, tx, f, stored)
		return nil
	})
	if errors.Is(err, model.ErrAlreadyStored) {
		return model.Build{}, r.refusal(ctx, f, err)
	}
	if err != nil {
		return model.Build{}, err
	}
	reportNotified(ctx, r.logger, stored.ID, capped, notifyErr)
	return stored, nil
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
	var canceled bool
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) (err error) {
		canceled, err = cancel(ctx, tx, "UPDATE builds AS f SET canceled_at = now() WHERE f.id = $1 AND "+fileUnfinished+" RETURNING f.id::text", f.BuildID)
		return err
	})
	if err == nil && !canceled {
		return r.refusal(ctx, f, model.ErrAlreadyStored)
	}
	return err
}

func (r models) CancelExpired(ctx context.Context, now time.Time) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		_, err := cancel(ctx, tx, `UPDATE builds SET canceled_at = now()
			WHERE id IN (SELECT f.id FROM builds f WHERE f.upload_expires_at <= $1 AND `+fileUnfinished+` FOR UPDATE SKIP LOCKED)
			RETURNING id::text`, now)
		return err
	})
}

func cancel(ctx context.Context, tx pgx.Tx, update string, args ...any) (bool, error) {
	rows, err := tx.Query(ctx, update, args...)
	if err != nil {
		return false, fmt.Errorf("cancel uploads: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, fmt.Errorf("cancel uploads: %w", err)
	}
	if len(ids) == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads WHERE id = ANY($1::uuid[]) FOR UPDATE", ids); err != nil {
		return false, fmt.Errorf("lock uploads: %w", err)
	}
	if err := enqueuePurges(ctx, tx, "file_id = ANY($1::uuid[])", ids); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM uploads WHERE id = ANY($1::uuid[])", ids); err != nil {
		return false, fmt.Errorf("release uploads: %w", err)
	}
	return true, nil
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
	byOrganization := map[string][]model.Abandoned{}
	for _, f := range list {
		byOrganization[f.OrganizationID] = append(byOrganization[f.OrganizationID], f)
	}
	for organizationID, group := range byOrganization {
		for batch := range slices.Chunk(group, purgeBatchSize) {
			payload, err := json.Marshal(batch)
			if err != nil {
				return fmt.Errorf("encode files to purge: %w", err)
			}
			if err := enqueue(ctx, tx, job.Job{ID: uuid.NewV7().String(), OrganizationID: organizationID, Kind: model.KindPurgeFiles, Payload: payload}); err != nil {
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
