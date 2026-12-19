package postgres

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/core/telemetry"
)

const subscribersUnderCap = `SELECT coalesce(array_agg(s.id::text) FILTER (WHERE s.pending < c.max_pending), '{}'),
		coalesce(array_agg(s.id::text) FILTER (WHERE s.pending >= c.max_pending), '{}'), api.notification_retries($1), c.max_pending
	FROM (SELECT coalesce(admin.max_pending_notifications($1), $2) AS max_pending) c LEFT JOIN subscriptions s ON s.organization_id = $1
	GROUP BY c.max_pending`

type notified struct {
	event      subscription.Event
	capped     []string
	maxPending int
	err        error
}

func (r models) notifying(ctx context.Context, change func(pgx.Tx) ([]notified, error)) error {
	var notices []notified
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) (err error) {
		notices, err = change(tx)
		return err
	})
	if err != nil {
		return err
	}
	for _, n := range notices {
		n.report(ctx, r.logger)
	}
	return nil
}

func (r models) tryNotify(ctx context.Context, tx pgx.Tx, organizationID string, event subscription.Event, deletedTags map[string]string) notified {
	n := notified{event: event}
	n.err = pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) (err error) {
		n.capped, n.maxPending, err = r.notify(ctx, tx, organizationID, event, deletedTags)
		return err
	})
	return n
}

func (n notified) report(ctx context.Context, logger log.Logger) {
	event, subject := attribute.String("event", n.event.Type), attribute.String("subject", cmp.Or(n.event.Build.ID, n.event.Version.ID, n.event.Model.ID))
	if n.err != nil {
		telemetry.Error(ctx, logger, "changed without notifying its subscribers", event, subject, telemetry.ErrorAttr(n.err))
	}
	for _, id := range n.capped {
		telemetry.Warn(ctx, logger, "notification skipped for a subscription at its cap of pending notifications", event, subject, attribute.String("subscription", id), attribute.Int("pending", n.maxPending))
	}
}

func (r models) notify(ctx context.Context, tx pgx.Tx, organizationID string, event subscription.Event, deletedTags map[string]string) ([]string, int, error) {
	if err := lockSubscriptions(ctx, tx, organizationID); err != nil {
		return nil, 0, err
	}
	event.ID, event.CreatedAt = uuid.NewV7().String(), time.Now().UTC()
	encoded, err := json.Marshal(event)
	if err != nil {
		return nil, 0, fmt.Errorf("encode event: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO notifications (id, organization_id, created_at, event, deleted_tags) VALUES ($1, $2, $3, $4, $5)", event.ID, organizationID, event.CreatedAt, encoded, deletedTags); err != nil {
		return nil, 0, fmt.Errorf("keep notification: %w", err)
	}
	var subscribers, capped []string
	var retries, maxPending int
	if err := tx.QueryRow(ctx, subscribersUnderCap, organizationID, r.defaultMaxPendingNotifications).Scan(&subscribers, &capped, &retries, &maxPending); err != nil {
		return nil, 0, fmt.Errorf("find subscribers: %w", err)
	}
	payloads := make([][]byte, len(subscribers))
	for i, id := range subscribers {
		if payloads[i], err = json.Marshal(subscription.Notification{SubscriptionID: id, Event: encoded, DeletedTags: deletedTags, Retries: retries}); err != nil {
			return nil, 0, fmt.Errorf("encode notification: %w", err)
		}
	}
	if _, err := enqueue(ctx, tx, organizationID, subscription.KindNotifyUpload, payloads...); err != nil {
		return nil, 0, err
	}
	return capped, maxPending, nil
}

func (r subscriptions) Storage(ctx context.Context, organizationID, modelID string, deletedTags map[string]string) (subscription.Storage, error) {
	var s subscription.Storage
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		tags := deletedTags
		if tags == nil {
			err := tx.QueryRow(ctx, "SELECT "+modelTags+" FROM models m WHERE m.id = $1 AND m.organization_id = $2", modelID, organizationID).Scan(&tags)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read model tags: %w", err)
			}
		}
		if s, err = modelUsage(ctx, tx, organizationID, modelID); err != nil {
			return err
		}
		s.Tags, err = tagUsage(ctx, tx, organizationID, tags)
		return err
	})
	return s, err
}

func modelUsage(ctx context.Context, tx pgx.Tx, organizationID, modelID string) (subscription.Storage, error) {
	rows, err := tx.Query(ctx, `SELECT n.id::text, n.name, n.used,
			coalesce((SELECT jsonb_agg(jsonb_build_object('id', f.id, 'runtime', f.runtime, 'quantization', f.quantization, 'size', f.size) ORDER BY f.created_at, f.id)
				FROM builds f WHERE f.version_id = n.id AND `+fileStored+`), '[]'),
			n.total
		FROM (SELECT v.id, v.name, u.used, sum(u.used) OVER ()::bigint AS total
			FROM versions v CROSS JOIN LATERAL (SELECT `+versionUsedStorage+` AS used) u
			JOIN models m ON m.id = v.model_id AND m.organization_id = $3
			WHERE v.model_id = $1 ORDER BY v.id DESC LIMIT $2) n
		ORDER BY n.id DESC`, modelID, subscription.MaxEventVersions, organizationID)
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

func tagUsage(ctx context.Context, tx pgx.Tx, organizationID string, tags map[string]string) ([]model.TagTotal, error) {
	rows, err := tx.Query(ctx, `SELECT t.key, t.value, coalesce(sum(`+modelUsedStorage+`), 0)::bigint, coalesce(l.storage_limit, $3)
		FROM jsonb_each_text($2::jsonb) AS t(key, value)
		LEFT JOIN tag_limits l ON l.organization_id = $1 AND l.key = t.key AND l.value = t.value
		LEFT JOIN (model_tags o JOIN models m ON m.id = o.model_id AND m.organization_id = $1) ON o.key = t.key AND o.value = t.value
		GROUP BY t.key, t.value, l.storage_limit ORDER BY t.key`, organizationID, tags, organization.Unlimited)
	if err != nil {
		return nil, fmt.Errorf("sum tag storage: %w", err)
	}
	totals, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.TagTotal])
	if err != nil {
		return nil, fmt.Errorf("sum tag storage: %w", err)
	}
	return totals, nil
}
