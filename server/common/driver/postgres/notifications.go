package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/core/telemetry"
)

const subscribersUnderCap = `SELECT coalesce(array_agg(s.id::text) FILTER (WHERE p.pending < $2), '{}'),
		coalesce(array_agg(s.id::text) FILTER (WHERE p.pending >= $2), '{}')
	FROM subscriptions s CROSS JOIN LATERAL (
		SELECT count(*) AS pending FROM (SELECT 1 FROM jobs j WHERE j.kind = '` + subscription.KindNotifyUpload + `' AND j.payload->>'subscription_id' = s.id::text LIMIT $2) c
	) p
	WHERE s.organization_id = $1`

func tryNotifyStored(ctx context.Context, tx pgx.Tx, f model.FileRef, b model.Build) (capped []string, err error) {
	err = pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error {
		capped, err = notifyStored(ctx, tx, f, b)
		return err
	})
	return capped, err
}

func reportNotified(ctx context.Context, logger log.Logger, buildID string, capped []string, err error) {
	if err != nil {
		telemetry.Error(ctx, logger, "build stored without notifying its subscribers", attribute.String("build", buildID), telemetry.ErrorAttr(err))
	}
	for _, id := range capped {
		telemetry.Warn(ctx, logger, "notification skipped for a subscription at its cap of pending notifications", attribute.String("build", buildID), attribute.String("subscription", id), attribute.Int("pending", subscription.MaxPendingNotifications))
	}
}

func notifyStored(ctx context.Context, tx pgx.Tx, f model.FileRef, b model.Build) ([]string, error) {
	var organizationID string
	var m, v subscription.Named
	err := tx.QueryRow(ctx, `SELECT m.organization_id::text, m.id::text, m.name, v.id::text, v.name FROM `+fileOwner,
		f.ModelID, f.VersionID, f.BuildID).Scan(&organizationID, &m.ID, &m.Name, &v.ID, &v.Name)
	if err != nil {
		return nil, fmt.Errorf("find stored build: %w", err)
	}
	if err := lockSubscriptions(ctx, tx, organizationID); err != nil {
		return nil, err
	}
	var subscribers, capped []string
	if err := tx.QueryRow(ctx, subscribersUnderCap, organizationID, subscription.MaxPendingNotifications).Scan(&subscribers, &capped); err != nil {
		return nil, fmt.Errorf("find subscribers: %w", err)
	}
	if len(subscribers) == 0 {
		return capped, nil
	}
	storage, err := modelUsage(ctx, tx, f.ModelID)
	if err != nil {
		return nil, err
	}
	if storage.Tags, err = tagUsage(ctx, tx, organizationID, f.ModelID); err != nil {
		return nil, err
	}
	stored := subscription.StoredBuild{Build: subscription.Build{ID: b.ID, Runtime: b.Runtime, Quantization: b.Quantization, Size: b.Size}, SHA256: b.SHA256}
	event := subscription.BuildStored(m, v, stored, storage, time.Now().UTC())
	encoded, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("encode event: %w", err)
	}
	for _, id := range subscribers {
		payload, err := json.Marshal(subscription.Notification{SubscriptionID: id, Event: encoded})
		if err != nil {
			return nil, fmt.Errorf("encode notification: %w", err)
		}
		if err := enqueue(ctx, tx, job.Job{ID: uuid.NewV7().String(), OrganizationID: organizationID, Kind: subscription.KindNotifyUpload, Payload: payload}); err != nil {
			return nil, err
		}
	}
	return capped, nil
}

func modelUsage(ctx context.Context, tx pgx.Tx, modelID string) (subscription.Storage, error) {
	rows, err := tx.Query(ctx, `SELECT n.id::text, n.name, n.used,
			coalesce((SELECT jsonb_agg(jsonb_build_object('id', f.id, 'runtime', f.runtime, 'quantization', f.quantization, 'size', f.size) ORDER BY f.created_at, f.id)
				FROM builds f WHERE f.version_id = n.id AND `+fileStored+`), '[]'),
			n.total
		FROM (SELECT v.id, v.name, u.used, sum(u.used) OVER ()::bigint AS total
			FROM versions v CROSS JOIN LATERAL (SELECT coalesce(sum(s.used), 0)::bigint AS used FROM build_usage s WHERE s.version_id = v.id) u
			WHERE v.model_id = $1 ORDER BY v.id DESC LIMIT $2) n
		ORDER BY n.id DESC`, modelID, subscription.MaxEventVersions)
	if err != nil {
		return subscription.Storage{}, fmt.Errorf("sum model storage: %w", err)
	}
	var s subscription.Storage
	s.Versions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (subscription.VersionUsage, error) {
		var v subscription.VersionUsage
		return v, row.Scan(&v.ID, &v.Name, &v.UsedStorage, &v.Builds, &s.ModelUsedStorage)
	})
	if err != nil {
		return subscription.Storage{}, fmt.Errorf("sum model storage: %w", err)
	}
	return s, nil
}

func tagUsage(ctx context.Context, tx pgx.Tx, organizationID, modelID string) ([]subscription.TagUsage, error) {
	rows, err := tx.Query(ctx, `SELECT t.key, t.value, coalesce(sum(`+modelUsedStorage+`), 0)::bigint, coalesce(l.storage_limit, $3)
		FROM model_tags t
		LEFT JOIN tag_limits l ON l.organization_id = $1 AND l.key = t.key AND l.value = t.value
		JOIN model_tags o ON o.key = t.key AND o.value = t.value
		JOIN models m ON m.id = o.model_id AND m.organization_id = $1
		WHERE t.model_id = $2
		GROUP BY t.key, t.value, l.storage_limit ORDER BY t.key`, organizationID, modelID, organization.Unlimited)
	if err != nil {
		return nil, fmt.Errorf("sum tag storage: %w", err)
	}
	tags, err := pgx.CollectRows(rows, pgx.RowToStructByPos[subscription.TagUsage])
	if err != nil {
		return nil, fmt.Errorf("sum tag storage: %w", err)
	}
	return tags, nil
}
