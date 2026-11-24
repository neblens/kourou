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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/domain/job"
	"github.com/neblens/kourou/domain/model"
)

const (
	deadlockDetected  = "40P01"
	maxDeleteAttempts = 3
	purgeBatchSize    = 100
	versionColumns    = "v.id, v.name, coalesce(v.config_size, 0), v.config_sha256, coalesce(v.weights_size, 0), v.weights_sha256, v.created_at, coalesce(v.config_object::text, ''), coalesce(v.weights_object::text, '')"
	versionStored     = "v.config_size IS NOT NULL AND v.weights_size IS NOT NULL"
	fileMissing       = "(v.config_size IS NULL OR v.weights_size IS NULL)"
	versionUnfinished = "v.cancelled_at IS NULL AND " + fileMissing
	versionCancelled  = "(v.cancelled_at IS NOT NULL OR (v.upload_expires_at <= now() AND " + fileMissing + "))"
	versionFiles      = `SELECT m.organisation_id, v.id, f.file, coalesce(u.object, f.object)::text, coalesce(u.storage_upload_id, '')
		FROM versions v JOIN models m ON m.id = v.model_id
		CROSS JOIN LATERAL (VALUES ('config', v.config_object), ('weights', v.weights_object)) AS f (file, object)
		LEFT JOIN uploads u ON u.version_id = v.id AND u.file = f.file
		WHERE coalesce(u.object, f.object) IS NOT NULL`
	modelUsedStorage = `coalesce((SELECT sum(CASE WHEN v.config_object IS NOT NULL THEN v.config_size ELSE 0 END + CASE WHEN v.weights_object IS NOT NULL THEN v.weights_size ELSE 0 END
		+ coalesce((SELECT sum(u.received) FROM uploads u WHERE u.version_id = v.id), 0)) FROM versions v WHERE v.model_id = m.id), 0)::bigint`
)

var storeFile = map[string]string{
	model.FileConfig:  "UPDATE versions AS v SET config_size = $2, config_object = $3 WHERE v.id = $1 AND v.config_size IS NULL AND NOT " + versionCancelled + " RETURNING " + versionColumns,
	model.FileWeights: "UPDATE versions AS v SET weights_size = $2, weights_object = $3 WHERE v.id = $1 AND v.weights_size IS NULL AND NOT " + versionCancelled + " RETURNING " + versionColumns,
}

type models struct {
	pool *pgxpool.Pool
}

func (r models) CreateModel(ctx context.Context, organisationID, name string) (model.Model, error) {
	m := model.Model{Name: name, Tags: map[string]string{}}
	err := r.pool.QueryRow(ctx, "INSERT INTO models (id, organisation_id, name) VALUES ($1, $2, $3) RETURNING id, created_at", uuid.NewV7().String(), organisationID, name).Scan(&m.ID, &m.CreatedAt)
	if err != nil {
		return model.Model{}, fmt.Errorf("create model: %w", err)
	}
	return m, nil
}

func (r models) ListModels(ctx context.Context, organisationID string, tag model.Tag) ([]model.Model, error) {
	query := `SELECT m.id, m.name, m.created_at, coalesce((SELECT jsonb_object_agg(t.key, t.value) FROM model_tags t WHERE t.model_id = m.id), '{}') FROM models m`
	args := []any{organisationID}
	if tag != (model.Tag{}) {
		query += " JOIN model_tags f ON f.model_id = m.id AND f.key = $2 AND f.value = $3"
		args = append(args, tag.Key, tag.Value)
	}
	rows, err := r.pool.Query(ctx, query+" WHERE m.organisation_id = $1 ORDER BY m.name, m.created_at", args...)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Model])
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	return list, nil
}

func (r models) ListVersions(ctx context.Context, organisationID, modelID string) ([]model.Version, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2)", modelID, organisationID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("find model: %w", err)
	}
	if !exists {
		return nil, model.ErrNotFound
	}
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+" FROM versions v WHERE v.model_id = $1 AND "+versionStored+" ORDER BY v.created_at, v.name", modelID)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Version])
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return versions, nil
}

func (r models) Version(ctx context.Context, organisationID, modelID, versionID string) (model.Version, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+` FROM versions v JOIN models m ON m.id = v.model_id
		WHERE m.organisation_id = $1 AND v.model_id = $2 AND v.id = $3 AND `+versionStored, organisationID, modelID, versionID)
	if err != nil {
		return model.Version{}, fmt.Errorf("find version: %w", err)
	}
	return one[model.Version](rows, model.ErrNotFound)
}

func (r models) CreateVersion(ctx context.Context, organisationID, modelID string, v model.Version, uploadExpiresAt time.Time, uploads []model.Upload) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO versions (id, model_id, name, config_sha256, weights_sha256, upload_expires_at)
			SELECT $3, id, $4, $5, $6, $7 FROM models WHERE id = $2 AND organisation_id = $1 FOR KEY SHARE`,
			organisationID, modelID, v.ID, v.Name, v.ConfigSHA256, v.WeightsSHA256, uploadExpiresAt)
		if err != nil {
			return fmt.Errorf("insert version: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		for _, u := range uploads {
			if _, err := tx.Exec(ctx, "INSERT INTO uploads (version_id, file, size, object, storage_upload_id) VALUES ($1, $2, $3, $4, $5)", v.ID, u.File, u.Size, u.Object, u.StorageUploadID); err != nil {
				return fmt.Errorf("insert %s upload: %w", u.File, err)
			}
		}
		return nil
	})
}

func (r models) PendingVersion(ctx context.Context, modelID, versionID string) (model.PendingVersion, error) {
	rows, err := r.pool.Query(ctx, "SELECT m.organisation_id, "+versionColumns+", "+versionCancelled+` FROM versions v JOIN models m ON m.id = v.model_id
		WHERE v.model_id = $1 AND v.id = $2`, modelID, versionID)
	if err != nil {
		return model.PendingVersion{}, fmt.Errorf("find pending version: %w", err)
	}
	return one[model.PendingVersion](rows, model.ErrNotFound)
}

func (r models) Upload(ctx context.Context, versionID, file string) (model.Upload, error) {
	rows, err := r.pool.Query(ctx, "SELECT file, size, object::text, storage_upload_id, received, hash_state, etags FROM uploads WHERE version_id = $1 AND file = $2", versionID, file)
	if err != nil {
		return model.Upload{}, fmt.Errorf("find upload: %w", err)
	}
	u, err := one[model.Upload](rows, model.ErrAlreadyStored)
	if errors.Is(err, model.ErrAlreadyStored) {
		return model.Upload{}, r.refusal(ctx, versionID, err)
	}
	return u, err
}

func (r models) SaveProgress(ctx context.Context, versionID string, from int64, u model.Upload) error {
	tag, err := r.pool.Exec(ctx, `UPDATE uploads AS u SET storage_upload_id = $4, received = $5, hash_state = coalesce($6::bytea, ''), etags = coalesce($7::text[], '{}')
		FROM versions v WHERE v.id = u.version_id AND NOT `+versionCancelled+` AND u.version_id = $1 AND u.file = $2 AND u.received = $3`,
		versionID, u.File, from, u.StorageUploadID, u.Received, u.HashState, u.ETags)
	if err != nil {
		return fmt.Errorf("save upload progress: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.refusal(ctx, versionID, model.ErrWrongOffset)
	}
	return nil
}

func (r models) StoreFile(ctx context.Context, versionID, file string, size int64, object string) (model.Version, error) {
	rows, err := r.pool.Query(ctx, "WITH v AS ("+storeFile[file]+`), done AS (DELETE FROM uploads u USING v WHERE u.version_id = v.id AND u.file = $4)
		SELECT * FROM v`, versionID, size, object, file)
	if err != nil {
		return model.Version{}, fmt.Errorf("store file: %w", err)
	}
	v, err := one[model.Version](rows, model.ErrAlreadyStored)
	if errors.Is(err, model.ErrAlreadyStored) {
		return model.Version{}, r.refusal(ctx, versionID, err)
	}
	return v, err
}

func (r models) UploadStatus(ctx context.Context, organisationID, modelID, versionID string) (model.UploadStatus, error) {
	s := model.UploadStatus{VersionID: versionID}
	err := r.pool.QueryRow(ctx, `SELECT CASE WHEN `+versionCancelled+` THEN 'cancelled' WHEN `+versionStored+` THEN 'stored' ELSE 'uploading' END, v.upload_expires_at,
			coalesce(v.config_size, c.size, 0), coalesce(v.config_size, c.received, 0), coalesce(v.weights_size, w.size, 0), coalesce(v.weights_size, w.received, 0),
			coalesce(c.received = c.size, false), coalesce(w.received = w.size, false)
		FROM versions v JOIN models m ON m.id = v.model_id
		LEFT JOIN uploads c ON c.version_id = v.id AND c.file = 'config'
		LEFT JOIN uploads w ON w.version_id = v.id AND w.file = 'weights'
		WHERE m.organisation_id = $1 AND v.model_id = $2 AND v.id = $3`, organisationID, modelID, versionID,
	).Scan(&s.State, &s.UploadExpiresAt, &s.Config.Size, &s.Config.Received, &s.Weights.Size, &s.Weights.Received, &s.Config.Ready, &s.Weights.Ready)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.UploadStatus{}, model.ErrNotFound
	}
	if err != nil {
		return model.UploadStatus{}, fmt.Errorf("find upload status: %w", err)
	}
	return s, nil
}

func (r models) CancelVersion(ctx context.Context, versionID string) error {
	var cancelled bool
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) (err error) {
		cancelled, err = cancel(ctx, tx, "UPDATE versions AS v SET cancelled_at = now() WHERE v.id = $1 AND "+versionUnfinished+" RETURNING v.id::text", versionID)
		return err
	})
	if err == nil && !cancelled {
		return r.refusal(ctx, versionID, model.ErrAlreadyStored)
	}
	return err
}

func (r models) CancelExpired(ctx context.Context, now time.Time) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		_, err := cancel(ctx, tx, `UPDATE versions SET cancelled_at = now()
			WHERE id IN (SELECT v.id FROM versions v WHERE v.upload_expires_at <= $1 AND `+versionUnfinished+` FOR UPDATE SKIP LOCKED)
			RETURNING id::text`, now)
		return err
	})
}

func cancel(ctx context.Context, tx pgx.Tx, update string, args ...any) (bool, error) {
	rows, err := tx.Query(ctx, update, args...)
	if err != nil {
		return false, fmt.Errorf("cancel versions: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, fmt.Errorf("cancel versions: %w", err)
	}
	if len(ids) == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads WHERE version_id = ANY($1::uuid[]) FOR UPDATE", ids); err != nil {
		return false, fmt.Errorf("lock uploads: %w", err)
	}
	if err := enqueuePurges(ctx, tx, " AND v.id = ANY($1::uuid[])", ids); err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `WITH released AS (DELETE FROM uploads WHERE version_id = ANY($1::uuid[]))
		UPDATE versions SET config_object = NULL, weights_object = NULL WHERE id = ANY($1::uuid[])`, ids)
	if err != nil {
		return false, fmt.Errorf("release files: %w", err)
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

func (r models) refusal(ctx context.Context, versionID string, otherwise error) error {
	var cancelled bool
	err := r.pool.QueryRow(ctx, "SELECT "+versionCancelled+" FROM versions v WHERE v.id = $1", versionID).Scan(&cancelled)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find version state: %w", err)
	}
	if cancelled {
		return model.ErrCancelled
	}
	return otherwise
}

func (r models) DeleteVersion(ctx context.Context, organisationID, versionID string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM versions WHERE id = $1 FOR UPDATE", versionID); err != nil {
			return fmt.Errorf("lock version: %w", err)
		}
		if err := enqueuePurges(ctx, tx, " AND m.organisation_id = $1 AND v.id = $2", organisationID, versionID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM versions v USING models m
			WHERE m.id = v.model_id AND m.organisation_id = $1 AND v.id = $2`, organisationID, versionID)
		if err != nil {
			return fmt.Errorf("delete version: %w", err)
		}
		return nil
	})
}

func (r models) DeleteModel(ctx context.Context, organisationID, modelID string) error {
	for attempt := 1; ; attempt++ {
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error { return deleteModel(ctx, tx, organisationID, modelID) })
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != deadlockDetected || attempt == maxDeleteAttempts {
			return err
		}
	}
}

func deleteModel(ctx context.Context, tx pgx.Tx, organisationID, modelID string) error {
	locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2 FOR UPDATE", modelID, organisationID)
	if err != nil {
		return fmt.Errorf("lock model: %w", err)
	}
	if locked.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM versions WHERE model_id = $1 FOR UPDATE", modelID); err != nil {
		return fmt.Errorf("lock versions: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads u JOIN versions v ON v.id = u.version_id WHERE v.model_id = $1 FOR UPDATE OF u", modelID); err != nil {
		return fmt.Errorf("lock uploads: %w", err)
	}
	if err := enqueuePurges(ctx, tx, " AND v.model_id = $1", modelID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM versions WHERE model_id = $1", modelID); err != nil {
		return fmt.Errorf("delete versions: %w", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM models WHERE id = $1", modelID); err != nil {
		return fmt.Errorf("delete model: %w", err)
	}
	return nil
}

func (r models) SetTag(ctx context.Context, organisationID, modelID string, t model.Tag, limit int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2 FOR NO KEY UPDATE", modelID, organisationID)
		if err != nil {
			return fmt.Errorf("lock model: %w", err)
		}
		if locked.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		set, err := tx.Exec(ctx, `INSERT INTO model_tags (model_id, key, value) SELECT $1::uuid, $2, $3
			WHERE (SELECT count(*) FROM model_tags WHERE model_id = $1::uuid AND key <> $2) < $4
			ON CONFLICT (model_id, key) DO UPDATE SET value = EXCLUDED.value`, modelID, t.Key, t.Value, limit)
		if err != nil {
			return fmt.Errorf("set tag: %w", err)
		}
		if set.RowsAffected() == 0 {
			return model.ErrTooManyTags
		}
		return nil
	})
}

func (r models) RemoveTag(ctx context.Context, organisationID, modelID, key string) error {
	var found bool
	err := r.pool.QueryRow(ctx, `WITH m AS (SELECT id FROM models WHERE id = $1 AND organisation_id = $2),
		removed AS (DELETE FROM model_tags t USING m WHERE t.model_id = m.id AND t.key = $3)
		SELECT EXISTS (SELECT 1 FROM m)`, modelID, organisationID, key).Scan(&found)
	if err != nil {
		return fmt.Errorf("remove tag: %w", err)
	}
	if !found {
		return model.ErrNotFound
	}
	return nil
}

func (r models) KeyStorage(ctx context.Context, organisationID, key string) (model.KeyStorage, error) {
	rows, err := r.pool.Query(ctx, `SELECT t.value, sum(s.used)::bigint
		FROM (SELECT m.id, `+modelUsedStorage+` AS used FROM models m WHERE m.organisation_id = $1) s
		LEFT JOIN model_tags t ON t.model_id = s.id AND t.key = $2
		GROUP BY t.value ORDER BY t.value`, organisationID, key)
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	s := model.KeyStorage{Key: key, Values: []model.TagUsage{}}
	var value *string
	var used int64
	_, err = pgx.ForEachRow(rows, []any{&value, &used}, func() error {
		if value == nil {
			s.Untagged = used
		} else {
			s.Values = append(s.Values, model.TagUsage{Value: *value, UsedStorage: used})
		}
		return nil
	})
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	return s, nil
}

func (r models) TaggedModels(ctx context.Context, organisationID string, t model.Tag) ([]model.ModelUsage, error) {
	rows, err := r.pool.Query(ctx, `SELECT m.id, m.name, `+modelUsedStorage+`
		FROM models m JOIN model_tags t ON t.model_id = m.id AND t.key = $2 AND t.value = $3
		WHERE m.organisation_id = $1 ORDER BY m.name, m.created_at`, organisationID, t.Key, t.Value)
	if err != nil {
		return nil, fmt.Errorf("list tagged models: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.ModelUsage])
	if err != nil {
		return nil, fmt.Errorf("list tagged models: %w", err)
	}
	return list, nil
}

func one[T any](rows pgx.Rows, missing error) (T, error) {
	v, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[T])
	if errors.Is(err, pgx.ErrNoRows) {
		return v, missing
	}
	if err != nil {
		return v, fmt.Errorf("read row: %w", err)
	}
	return v, nil
}
