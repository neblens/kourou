package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func insertTags(ctx context.Context, tx pgx.Tx, modelID string, tags map[string]string) error {
	if len(tags) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, "INSERT INTO model_tags (model_id, key, value) SELECT $1, key, value FROM jsonb_each_text($2::jsonb)", modelID, tags); err != nil {
		return fmt.Errorf("insert tags: %w", err)
	}
	return nil
}

func (r models) SetTag(ctx context.Context, organizationID, modelID string, t model.Tag, limit int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organization_id = $2 FOR NO KEY UPDATE", modelID, organizationID)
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

func (r models) RemoveTag(ctx context.Context, organizationID, modelID, key string) error {
	var found bool
	err := r.pool.QueryRow(ctx, `WITH m AS (SELECT id FROM models WHERE id = $1 AND organization_id = $2),
		removed AS (DELETE FROM model_tags t USING m WHERE t.model_id = m.id AND t.key = $3)
		SELECT EXISTS (SELECT 1 FROM m)`, modelID, organizationID, key).Scan(&found)
	if err != nil {
		return fmt.Errorf("remove tag: %w", err)
	}
	if !found {
		return model.ErrNotFound
	}
	return nil
}

func (r models) KeyStorage(ctx context.Context, organizationID, key string) (model.KeyStorage, error) {
	rows, err := r.pool.Query(ctx, `WITH usage AS (SELECT t.value, sum(s.used)::bigint AS used
			FROM (SELECT m.id, `+modelUsedStorage+` AS used FROM models m WHERE m.organization_id = $1) s
			LEFT JOIN model_tags t ON t.model_id = s.id AND t.key = $2
			GROUP BY t.value),
		limits AS (SELECT value, storage_limit FROM tag_limits WHERE organization_id = $1 AND key = $2)
		SELECT coalesce(u.value, l.value), coalesce(u.used, 0), coalesce(l.storage_limit, $3)
		FROM usage u FULL JOIN limits l ON l.value = u.value
		ORDER BY 1`, organizationID, key, organization.Unlimited)
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	s := model.KeyStorage{Key: key, Values: []model.TagUsage{}}
	var value *string
	var used, limit int64
	_, err = pgx.ForEachRow(rows, []any{&value, &used, &limit}, func() error {
		if value == nil {
			s.Untagged = used
		} else {
			s.Values = append(s.Values, model.TagUsage{Value: *value, UsedStorage: used, StorageLimit: limit})
		}
		return nil
	})
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	return s, nil
}

func (r models) TagStorage(ctx context.Context, organizationID string, t model.Tag) ([]model.ModelUsage, int64, error) {
	var list []model.ModelUsage
	limit := organization.Unlimited
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT m.id, m.name, `+modelUsedStorage+`
			FROM models m JOIN model_tags t ON t.model_id = m.id AND t.key = $2 AND t.value = $3
			WHERE m.organization_id = $1 ORDER BY m.name, m.created_at`, organizationID, t.Key, t.Value)
		if err != nil {
			return fmt.Errorf("list tagged models: %w", err)
		}
		if list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[model.ModelUsage]); err != nil {
			return fmt.Errorf("list tagged models: %w", err)
		}
		err = tx.QueryRow(ctx, "SELECT storage_limit FROM tag_limits WHERE organization_id = $1 AND key = $2 AND value = $3", organizationID, t.Key, t.Value).Scan(&limit)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read tag limit: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return list, limit, nil
}

func (r models) SetTagLimit(ctx context.Context, organizationID string, t model.Tag, limit int64, maxLimits int) error {
	if limit == organization.Unlimited {
		if _, err := r.pool.Exec(ctx, "DELETE FROM tag_limits WHERE organization_id = $1 AND key = $2 AND value = $3", organizationID, t.Key, t.Value); err != nil {
			return fmt.Errorf("lift tag limit: %w", err)
		}
		return nil
	}
	set, err := r.pool.Exec(ctx, `INSERT INTO tag_limits (organization_id, key, value, storage_limit) SELECT $1::uuid, $2, $3, $4
		WHERE (SELECT count(*) FROM tag_limits WHERE organization_id = $1::uuid AND (key, value) <> ($2, $3)) < $5
		ON CONFLICT (organization_id, key, value) DO UPDATE SET storage_limit = EXCLUDED.storage_limit`, organizationID, t.Key, t.Value, limit, maxLimits)
	if err != nil {
		return fmt.Errorf("set tag limit: %w", err)
	}
	if set.RowsAffected() == 0 {
		return model.ErrTooManyTagLimits
	}
	return nil
}
