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

var fileTables = map[string]string{model.FileArchive: "versions", model.FileBuild: "builds"}

func fileTable(f model.FileRef) string {
	return fileTables[f.Kind()]
}

func fileOwner(f model.FileRef) string {
	if f.Kind() == model.FileBuild {
		return "builds f JOIN versions v ON v.id = f.version_id JOIN models m ON m.id = v.model_id AND m.id = $1 AND v.id = $2 AND f.id = $3"
	}
	return "versions f JOIN models m ON m.id = f.model_id AND m.id = $1 AND f.id = $2 AND f.id = $3"
}

func (r models) PendingFile(ctx context.Context, f model.FileRef) (model.PendingFile, error) {
	rows, err := r.pool.Query(ctx, "SELECT m.organisation_id, f.sha256, coalesce(f.object::text, ''), "+fileCancelled+" FROM "+fileOwner(f), f.ModelID, f.VersionID, f.ID())
	if err != nil {
		return model.PendingFile{}, fmt.Errorf("find pending file: %w", err)
	}
	return one[model.PendingFile](rows, model.ErrNotFound)
}

func (r models) Upload(ctx context.Context, f model.FileRef) (model.Upload, error) {
	rows, err := r.pool.Query(ctx, "SELECT size, object::text, storage_upload_id, received, hash_state, etags FROM uploads WHERE id = $1", f.ID())
	if err != nil {
		return model.Upload{}, fmt.Errorf("find upload: %w", err)
	}
	u, err := one[model.Upload](rows, model.ErrAlreadyStored)
	if errors.Is(err, model.ErrAlreadyStored) {
		return model.Upload{}, r.refusal(ctx, f, err)
	}
	return u, err
}

func (r models) SaveProgress(ctx context.Context, f model.FileRef, from int64, u model.Upload) error {
	tag, err := r.pool.Exec(ctx, `UPDATE uploads AS u SET storage_upload_id = $3, received = $4, hash_state = coalesce($5::bytea, ''), etags = coalesce($6::text[], '{}')
		FROM `+fileTable(f)+` f WHERE f.id = u.id AND NOT `+fileCancelled+` AND u.id = $1 AND u.received = $2`,
		f.ID(), from, u.StorageUploadID, u.Received, u.HashState, u.ETags)
	if err != nil {
		return fmt.Errorf("save upload progress: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.refusal(ctx, f, model.ErrWrongOffset)
	}
	return nil
}

func insertUpload(ctx context.Context, tx pgx.Tx, f model.FileRef, u model.Upload) error {
	_, err := tx.Exec(ctx, "INSERT INTO uploads (id, version_id, build_id, size, object, storage_upload_id) VALUES ($1, $2, nullif($3, '')::uuid, $4, $5, $6)",
		f.ID(), f.VersionID, f.BuildID, u.Size, u.Object, u.StorageUploadID)
	if err != nil {
		return fmt.Errorf("insert upload: %w", err)
	}
	return nil
}

func lockStored(ctx context.Context, tx pgx.Tx, organisationID string, f model.FileRef) error {
	locked, err := tx.Exec(ctx, "SELECT 1 FROM "+fileOwner(f)+" WHERE m.organisation_id = $4 AND "+fileStored+" FOR UPDATE OF f", f.ModelID, f.VersionID, f.ID(), organisationID)
	if err != nil {
		return fmt.Errorf("lock file: %w", err)
	}
	if locked.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

func (r models) StoreFile(ctx context.Context, f model.FileRef, size int64, object string) (model.Version, error) {
	return store[model.Version](ctx, r, f, versionColumns, size, object)
}

func store[T any](ctx context.Context, r models, f model.FileRef, columns string, size int64, object string) (T, error) {
	rows, err := r.pool.Query(ctx, `WITH f AS (UPDATE `+fileTable(f)+` AS f SET size = $2, object = $3
			WHERE f.id = $1 AND f.size IS NULL AND NOT `+fileCancelled+` RETURNING `+columns+`),
		done AS (DELETE FROM uploads u USING f WHERE u.id = f.id)
		SELECT * FROM f`, f.ID(), size, object)
	if err != nil {
		return *new(T), fmt.Errorf("store file: %w", err)
	}
	stored, err := one[T](rows, model.ErrAlreadyStored)
	if errors.Is(err, model.ErrAlreadyStored) {
		return stored, r.refusal(ctx, f, err)
	}
	return stored, err
}

func (r models) UploadStatus(ctx context.Context, organisationID string, f model.FileRef) (model.UploadStatus, error) {
	s := model.UploadStatus{ID: f.ID()}
	err := r.pool.QueryRow(ctx, `SELECT CASE WHEN `+fileCancelled+` THEN 'cancelled' WHEN `+fileStored+` THEN 'stored' ELSE 'uploading' END, f.upload_expires_at,
			coalesce(f.size, u.size, 0), coalesce(f.size, u.received, 0)
		FROM `+fileOwner(f)+`
		LEFT JOIN uploads u ON u.id = f.id
		WHERE m.organisation_id = $4`, f.ModelID, f.VersionID, f.ID(), organisationID,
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
	var cancelled bool
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) (err error) {
		cancelled, err = cancel(ctx, tx, "UPDATE "+fileTable(f)+" AS f SET cancelled_at = now() WHERE f.id = $1 AND "+fileUnfinished+" RETURNING f.id::text", f.ID())
		return err
	})
	if err == nil && !cancelled {
		return r.refusal(ctx, f, model.ErrAlreadyStored)
	}
	return err
}

func (r models) CancelExpired(ctx context.Context, now time.Time) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		for _, kind := range []string{model.FileArchive, model.FileBuild} {
			table := fileTables[kind]
			_, err := cancel(ctx, tx, `UPDATE `+table+` SET cancelled_at = now()
				WHERE id IN (SELECT f.id FROM `+table+` f WHERE f.upload_expires_at <= $1 AND `+fileUnfinished+` FOR UPDATE SKIP LOCKED)
				RETURNING id::text`, now)
			if err != nil {
				return err
			}
		}
		return nil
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
	byOrganisation := map[string][]model.Abandoned{}
	for _, f := range list {
		byOrganisation[f.OrganisationID] = append(byOrganisation[f.OrganisationID], f)
	}
	for organisationID, group := range byOrganisation {
		for batch := range slices.Chunk(group, purgeBatchSize) {
			payload, err := json.Marshal(batch)
			if err != nil {
				return fmt.Errorf("encode files to purge: %w", err)
			}
			if err := enqueue(ctx, tx, job.Job{ID: uuid.NewV7().String(), OrganisationID: organisationID, Kind: model.KindPurgeFiles, Payload: payload}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r models) refusal(ctx context.Context, f model.FileRef, otherwise error) error {
	var cancelled bool
	err := r.pool.QueryRow(ctx, "SELECT "+fileCancelled+" FROM "+fileTable(f)+" f WHERE f.id = $1", f.ID()).Scan(&cancelled)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find upload state: %w", err)
	}
	if cancelled {
		return model.ErrCancelled
	}
	return otherwise
}
