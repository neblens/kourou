package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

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

func recordTagStorage(ctx context.Context, tx pgx.Tx, organizationID, modelID string, gone map[string]string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('tag storage ' || $1, 0))", organizationID); err != nil {
		return fmt.Errorf("lock tag storage: %w", err)
	}
	_, err := tx.Exec(ctx, `INSERT INTO tag_storage_usage (organization_id, key, value, month, bytes)
		SELECT $1, t.key, t.value, date_trunc('month', now() AT TIME ZONE 'UTC')::date, coalesce((SELECT sum(b.size)
			FROM model_tags o JOIN models m ON m.id = o.model_id JOIN versions v ON v.model_id = m.id JOIN builds b ON b.version_id = v.id
			WHERE m.organization_id = $1 AND o.key = t.key AND o.value = t.value), 0)
		FROM (SELECT key, value FROM model_tags WHERE model_id = $2 UNION SELECT key, value FROM jsonb_each_text($3::jsonb)) t
		ON CONFLICT (organization_id, key, value, month) DO UPDATE SET bytes = EXCLUDED.bytes`, organizationID, modelID, gone)
	if err != nil {
		return fmt.Errorf("record tag storage: %w", err)
	}
	return nil
}

func (r models) SetTag(ctx context.Context, organizationID, modelID string, t model.Tag, limits model.TagLimits, limit, maxLimits int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organization_id = $2 FOR NO KEY UPDATE", modelID, organizationID)
		if err != nil {
			return fmt.Errorf("lock model: %w", err)
		}
		if locked.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		var gone map[string]string
		if err := tx.QueryRow(ctx, "SELECT coalesce(jsonb_object_agg(key, value), '{}') FROM model_tags WHERE model_id = $1 AND key = $2", modelID, t.Key).Scan(&gone); err != nil {
			return fmt.Errorf("read tag: %w", err)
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
		if limits != (model.TagLimits{}) {
			if err := writeTagLimits(ctx, tx, organizationID, t, limits, maxLimits); err != nil {
				return err
			}
		}
		return recordTagStorage(ctx, tx, organizationID, modelID, gone)
	})
}

func (r models) RemoveTag(ctx context.Context, organizationID, modelID, key string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var found bool
		var gone map[string]string
		err := tx.QueryRow(ctx, `WITH m AS (SELECT id FROM models WHERE id = $1 AND organization_id = $2),
			removed AS (DELETE FROM model_tags t USING m WHERE t.model_id = m.id AND t.key = $3 RETURNING t.key, t.value)
			SELECT EXISTS (SELECT 1 FROM m), coalesce((SELECT jsonb_object_agg(key, value) FROM removed), '{}')`, modelID, organizationID, key).Scan(&found, &gone)
		if err != nil {
			return fmt.Errorf("remove tag: %w", err)
		}
		if !found {
			return model.ErrNotFound
		}
		return recordTagStorage(ctx, tx, organizationID, modelID, gone)
	})
}

const tagMonths = `SELECT n.value, jsonb_agg(jsonb_build_object('month', to_char(m.month, 'YYYY-MM'), 'downloaded_bytes', coalesce(d.bytes, 0), 'stored_bytes', coalesce(s.bytes, 0)) ORDER BY m.month) AS months,
		bool_or(coalesce(d.bytes, 0) <> 0 OR coalesce(s.bytes, 0) <> 0) AS used
	FROM named n CROSS JOIN (SELECT month::date FROM generate_series($4::date, $5::date, '1 month') month) m
	LEFT JOIN tag_download_usage d ON d.organization_id = $1 AND d.key = $2 AND d.value = n.value AND d.month = m.month
	LEFT JOIN LATERAL (SELECT bytes FROM tag_storage_usage s WHERE s.organization_id = $1 AND s.key = $2 AND s.value = n.value AND s.month <= m.month ORDER BY s.month DESC LIMIT 1) s ON true
	GROUP BY n.value`

func (r models) KeyStorage(ctx context.Context, organizationID, key string, first, last time.Time) (model.KeyStorage, error) {
	rows, err := r.pool.Query(ctx, `WITH usage AS (SELECT t.value, sum(s.used)::bigint AS used
			FROM (SELECT m.id, `+modelUsedStorage+` AS used FROM models m WHERE m.organization_id = $1) s
			LEFT JOIN model_tags t ON t.model_id = s.id AND t.key = $2
			GROUP BY t.value),
		limits AS (SELECT value, storage_limit, download_limit FROM tag_limits WHERE organization_id = $1 AND key = $2),
		named AS (SELECT value FROM usage WHERE value IS NOT NULL UNION SELECT value FROM limits
			UNION SELECT value FROM tag_download_usage WHERE organization_id = $1 AND key = $2 AND month BETWEEN $4 AND $5
			UNION SELECT value FROM tag_storage_usage WHERE organization_id = $1 AND key = $2 AND month <= $5),
		history AS (`+tagMonths+`)
		SELECT h.value, coalesce(u.used, 0), coalesce(l.storage_limit, $3), coalesce(l.download_limit, $3), h.months
		FROM history h LEFT JOIN usage u ON u.value = h.value LEFT JOIN limits l ON l.value = h.value
		WHERE h.used OR u.value IS NOT NULL OR l.value IS NOT NULL
		UNION ALL SELECT NULL, used, 0, 0, '[]' FROM usage WHERE value IS NULL
		ORDER BY 1`, organizationID, key, organization.Unlimited, first, last)
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	values, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		Value                      *string
		Used, Limit, DownloadLimit int64
		Months                     []model.MonthUsage
	}])
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	s := model.KeyStorage{Key: key, Values: []model.TagUsage{}}
	for _, v := range values {
		if v.Value == nil {
			s.Untagged = v.Used
		} else {
			s.Values = append(s.Values, model.TagUsage{Value: *v.Value, UsedStorage: v.Used, StorageLimit: v.Limit, DownloadLimit: v.DownloadLimit, Months: v.Months})
		}
	}
	return s, nil
}

func (r models) TagStorage(ctx context.Context, organizationID string, t model.Tag, first, last time.Time) (model.TagStorage, error) {
	s := model.TagStorage{StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited}
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT m.id, m.name, `+modelUsedStorage+`
			FROM models m JOIN model_tags t ON t.model_id = m.id AND t.key = $2 AND t.value = $3
			WHERE m.organization_id = $1 ORDER BY m.name, m.created_at`, organizationID, t.Key, t.Value)
		if err != nil {
			return fmt.Errorf("list tagged models: %w", err)
		}
		if s.Models, err = pgx.CollectRows(rows, pgx.RowToStructByPos[model.ModelUsage]); err != nil {
			return fmt.Errorf("list tagged models: %w", err)
		}
		err = tx.QueryRow(ctx, "SELECT storage_limit, download_limit FROM tag_limits WHERE organization_id = $1 AND key = $2 AND value = $3", organizationID, t.Key, t.Value).Scan(&s.StorageLimit, &s.DownloadLimit)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read tag limit: %w", err)
		}
		err = tx.QueryRow(ctx, `WITH named AS (SELECT $3::text AS value) SELECT months FROM (`+tagMonths+`) h`, organizationID, t.Key, t.Value, first, last).Scan(&s.Months)
		if err != nil {
			return fmt.Errorf("read tag months: %w", err)
		}
		return nil
	})
	if err != nil {
		return model.TagStorage{}, err
	}
	return s, nil
}

func (r models) SetTagLimits(ctx context.Context, organizationID string, t model.Tag, limits model.TagLimits, maxLimits int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		return writeTagLimits(ctx, tx, organizationID, t, limits, maxLimits)
	})
}

func writeTagLimits(ctx context.Context, tx pgx.Tx, organizationID string, t model.Tag, limits model.TagLimits, maxLimits int) error {
	var storage, download int64
	err := tx.QueryRow(ctx, `INSERT INTO tag_limits AS l (organization_id, key, value, storage_limit, download_limit)
		VALUES ($1, $2, $3, coalesce($4::bigint, $6::bigint), coalesce($5::bigint, $6::bigint))
		ON CONFLICT (organization_id, key, value) DO UPDATE SET storage_limit = coalesce($4::bigint, l.storage_limit), download_limit = coalesce($5::bigint, l.download_limit)
		RETURNING storage_limit, download_limit`, organizationID, t.Key, t.Value, limits.Storage, limits.Download, organization.Unlimited).Scan(&storage, &download)
	if err != nil {
		return fmt.Errorf("set tag limits: %w", err)
	}
	if storage == organization.Unlimited && download == organization.Unlimited {
		if _, err := tx.Exec(ctx, "DELETE FROM tag_limits WHERE organization_id = $1 AND key = $2 AND value = $3", organizationID, t.Key, t.Value); err != nil {
			return fmt.Errorf("lift tag limits: %w", err)
		}
		return nil
	}
	var others int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM tag_limits WHERE organization_id = $1 AND (key, value) <> ($2, $3)", organizationID, t.Key, t.Value).Scan(&others); err != nil {
		return fmt.Errorf("count tag limits: %w", err)
	}
	if others >= maxLimits {
		return model.ErrTooManyTagLimits
	}
	return nil
}
