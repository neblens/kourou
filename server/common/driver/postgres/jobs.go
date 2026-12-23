package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/job"
)

type jobs struct {
	pool *pgxpool.Pool
}

func enqueue(ctx context.Context, tx pgx.Tx, organizationID, kind string, payloads ...[]byte) ([]string, error) {
	ids := make([]string, len(payloads))
	for i := range ids {
		ids[i] = uuid.NewV7().String()
	}
	_, err := tx.Exec(ctx, "INSERT INTO jobs (id, organization_id, kind, payload) SELECT unnest($1::uuid[]), $2, $3, unnest($4::jsonb[])", ids, organizationID, kind, payloads)
	if err != nil {
		return nil, fmt.Errorf("enqueue %s job: %w", kind, err)
	}
	return ids, nil
}

func (q jobs) Claim(ctx context.Context, kinds []string, lease time.Duration) (job.Job, bool, error) {
	var j job.Job
	err := pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('claim jobs', 0))"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE jobs SET run_after = now() + $2::interval, claimed_until = now() + $2::interval, attempts = attempts + 1
			WHERE id = (SELECT id FROM jobs c WHERE kind = ANY($1) AND run_after <= now()
				AND (SELECT count(*) FROM jobs r WHERE r.organization_id = c.organization_id AND r.kind = c.kind AND r.claimed_until > now()) < $3
				ORDER BY run_after, id LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING id, organization_id, kind, payload, attempts, uuid_extract_timestamp(id), claimed_until`, kinds, lease, job.MaxRunningPerOrganization).Scan(&j.ID, &j.OrganizationID, &j.Kind, &j.Payload, &j.Attempts, &j.QueuedAt, &j.ClaimedUntil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return job.Job{}, false, nil
	}
	if err != nil {
		return job.Job{}, false, fmt.Errorf("claim job: %w", err)
	}
	return j, true, nil
}

func (q jobs) Renew(ctx context.Context, id string, until time.Time, lease time.Duration) (time.Time, error) {
	var renewed time.Time
	err := q.pool.QueryRow(ctx, `UPDATE jobs SET run_after = now() + $3::interval, claimed_until = now() + $3::interval
		WHERE id = $1 AND claimed_until = $2 AND claimed_until > now() RETURNING claimed_until`, id, until, lease).Scan(&renewed)
	if errors.Is(err, pgx.ErrNoRows) {
		err = job.ErrClaimLost
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("renew claim of job %s: %w", id, err)
	}
	return renewed, nil
}

func (q jobs) Done(ctx context.Context, id string) error {
	if _, err := q.pool.Exec(ctx, "DELETE FROM jobs WHERE id = $1", id); err != nil {
		return fmt.Errorf("finish job: %w", err)
	}
	return nil
}

func (q jobs) Retry(ctx context.Context, id string, delay time.Duration, reason string) error {
	_, err := q.pool.Exec(ctx, "UPDATE jobs SET run_after = now() + $2::interval, claimed_until = NULL, last_error = $3 WHERE id = $1", id, delay, reason)
	if err != nil {
		return fmt.Errorf("retry job: %w", err)
	}
	return nil
}

func (q jobs) Release(ctx context.Context, id string) error {
	if _, err := q.pool.Exec(ctx, "UPDATE jobs SET run_after = now(), claimed_until = NULL, attempts = attempts - 1 WHERE id = $1", id); err != nil {
		return fmt.Errorf("release job: %w", err)
	}
	return nil
}
