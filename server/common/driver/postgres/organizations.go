package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

const usageColumns = "id, name, to_char($1::date, 'YYYY-MM'), api.downloaded_bytes(id, $1::date), download_limit"

var (
	rateColumns         = rateColumnList()
	organizationColumns = "id, name, created_at, max_file_size, storage_limit, download_limit, api.used_storage(id), api.notification_retries(id), max_pending_notifications, max_replay_notifications, coalesce(storage_location, '" + model.DefaultLocation + "'), " + rateColumns
)

func rateColumnList() string {
	var columns []string
	for _, family := range organization.RateFamilies {
		columns = append(columns, family+"_rate_requests", family+"_rate_period_seconds")
	}
	return strings.Join(columns, ", ")
}

type ratePairs []*int

func newRatePairs() ratePairs {
	return make(ratePairs, 2*len(organization.RateFamilies))
}

func (p ratePairs) targets() []any {
	targets := make([]any, len(p))
	for i := range p {
		targets[i] = &p[i]
	}
	return targets
}

func (p ratePairs) limits() map[string]organization.Rate {
	limits := map[string]organization.Rate{}
	for i, family := range organization.RateFamilies {
		if requests, period := p[2*i], p[2*i+1]; requests != nil && period != nil {
			limits[family] = organization.Rate{Requests: *requests, PeriodSeconds: *period}
		}
	}
	return limits
}

func scanOrganization(row pgx.CollectableRow) (organization.Organization, error) {
	var o organization.Organization
	pairs := newRatePairs()
	if err := row.Scan(append([]any{&o.ID, &o.Name, &o.CreatedAt, &o.MaxFileSize, &o.StorageLimit, &o.DownloadLimit, &o.UsedStorage, &o.NotificationRetries, &o.MaxPendingNotifications, &o.MaxReplayNotifications, &o.StorageLocation}, pairs.targets()...)...); err != nil {
		return organization.Organization{}, err
	}
	o.RateLimits = pairs.limits()
	return o, nil
}

type organizations struct {
	pool *pgxpool.Pool
}

func (r organizations) Create(ctx context.Context, name, storageLocation string) (organization.Organization, error) {
	rows, err := r.pool.Query(ctx, "INSERT INTO organizations (id, name, storage_location) VALUES ($1, $2, nullif($3, $4)) RETURNING "+organizationColumns, uuid.NewV7().String(), name, storageLocation, model.DefaultLocation)
	if err != nil {
		return organization.Organization{}, fmt.Errorf("create organization: %w", err)
	}
	return attached(rows)
}

func attached(rows pgx.Rows) (organization.Organization, error) {
	o, err := oneBy(rows, scanOrganization, organization.ErrNotFound)
	if violates(err, foreignKeyViolation) {
		return organization.Organization{}, location.ErrNotFound
	}
	return o, err
}

func (r organizations) List(ctx context.Context, after string, limit int) ([]organization.Organization, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+organizationColumns+" FROM organizations WHERE id > $1 ORDER BY id LIMIT $2", startAfter(after, firstID), limit)
	if err != nil {
		return nil, fmt.Errorf("list organizations: %w", err)
	}
	list, err := pgx.CollectRows(rows, scanOrganization)
	if err != nil {
		return nil, fmt.Errorf("list organizations: %w", err)
	}
	return list, nil
}

func (r organizations) ByID(ctx context.Context, id string) (organization.Organization, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+organizationColumns+" FROM organizations WHERE id = $1", id)
	if err != nil {
		return organization.Organization{}, fmt.Errorf("find organization %s: %w", id, err)
	}
	return oneBy(rows, scanOrganization, organization.ErrNotFound)
}

func (r organizations) Update(ctx context.Context, id string, p organization.Patch) (organization.Organization, error) {
	sets := []string{
		"max_file_size = CASE WHEN $2::boolean THEN $3::bigint ELSE max_file_size END",
		"storage_limit = coalesce($4::bigint, storage_limit)",
		"download_limit = coalesce($5::bigint, download_limit)",
		"max_pending_notifications = CASE WHEN $6::boolean THEN $7::bigint ELSE max_pending_notifications END",
		"max_replay_notifications = CASE WHEN $8::boolean THEN $9::bigint ELSE max_replay_notifications END",
		"storage_location = CASE WHEN $10::text IS NULL THEN storage_location ELSE nullif($10, $11) END",
	}
	args := []any{id, p.SetsMaxFileSize, p.MaxFileSize, p.StorageLimit, p.DownloadLimit, p.SetsMaxPendingNotifications, p.MaxPendingNotifications, p.SetsMaxReplayNotifications, p.MaxReplayNotifications, p.StorageLocation, model.DefaultLocation}
	for _, family := range organization.RateFamilies {
		rate, ok := p.RateLimits[family]
		if !ok {
			continue
		}
		var requests, period *int
		if rate != nil {
			requests, period = &rate.Requests, &rate.PeriodSeconds
		}
		args = append(args, requests, period)
		sets = append(sets, fmt.Sprintf("%[1]s_rate_requests = $%[2]d, %[1]s_rate_period_seconds = $%[3]d", family, len(args)-1, len(args)))
	}
	var updated organization.Organization
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if p.StorageLocation != nil {
			if err := lockMove(ctx, tx, id, *p.StorageLocation); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, "UPDATE organizations SET "+strings.Join(sets, ", ")+" WHERE id = $1 RETURNING "+organizationColumns, args...)
		if err != nil {
			return fmt.Errorf("update organization %s: %w", id, err)
		}
		updated, err = attached(rows)
		return err
	})
	return updated, err
}

const organizationLocationKey = "hashtextextended('location ' || $1, 0)"

func lockMove(ctx context.Context, tx pgx.Tx, id, to string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock("+organizationLocationKey+")", id); err != nil {
		return fmt.Errorf("lock the location of organization %s: %w", id, err)
	}
	var from string
	var stored, unfinished int
	err := tx.QueryRow(ctx, "SELECT coalesce(o.storage_location, $2), b.stored, b.unfinished FROM organizations o, api.organization_builds(o.id) b WHERE o.id = $1", id, model.DefaultLocation).Scan(&from, &stored, &unfinished)
	if errors.Is(err, pgx.ErrNoRows) {
		return organization.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("count the builds of organization %s: %w", id, err)
	}
	if from != to && stored+unfinished > 0 {
		return organization.HasBuilds(stored, unfinished)
	}
	return nil
}

func (r organizations) Usage(ctx context.Context, month time.Time) ([]organization.Usage, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+usageColumns+" FROM organizations ORDER BY name, created_at", month)
	if err != nil {
		return nil, fmt.Errorf("list usage: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[organization.Usage])
	if err != nil {
		return nil, fmt.Errorf("list usage: %w", err)
	}
	return list, nil
}

func (r organizations) UsageByID(ctx context.Context, id string, month time.Time) (organization.Usage, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+usageColumns+" FROM organizations WHERE id = $2", month, id)
	if err != nil {
		return organization.Usage{}, fmt.Errorf("read usage of organization %s: %w", id, err)
	}
	return one[organization.Usage](rows, organization.ErrNotFound)
}
