package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/job"
)

type jobs struct {
	pool *pgxpool.Pool
}

func enqueue(ctx context.Context, tx pgx.Tx, j job.Job) error {
	_, err := tx.Exec(ctx, "INSERT INTO jobs (id, organisation_id, kind, payload) VALUES ($1, $2, $3, $4)", j.ID, j.OrganisationID, j.Kind, []byte(j.Payload))
	if err != nil {
		return fmt.Errorf("enqueue %s job: %w", j.Kind, err)
	}
	return nil
}

func (q jobs) Claim(ctx context.Context, kinds []string, lease time.Duration) (job.Job, bool, error) {
	var j job.Job
	err := q.pool.QueryRow(ctx, `UPDATE jobs SET run_after = now() + $2::interval, attempts = attempts + 1
		WHERE id = (SELECT id FROM jobs WHERE kind = ANY($1) AND run_after <= now() ORDER BY run_after LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, organisation_id, kind, payload, attempts`, kinds, lease).Scan(&j.ID, &j.OrganisationID, &j.Kind, &j.Payload, &j.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return job.Job{}, false, nil
	}
	if err != nil {
		return job.Job{}, false, fmt.Errorf("claim job: %w", err)
	}
	return j, true, nil
}

func (q jobs) Done(ctx context.Context, id string) error {
	if _, err := q.pool.Exec(ctx, "DELETE FROM jobs WHERE id = $1", id); err != nil {
		return fmt.Errorf("finish job: %w", err)
	}
	return nil
}

func (q jobs) Retry(ctx context.Context, id string, delay time.Duration, reason string) error {
	_, err := q.pool.Exec(ctx, "UPDATE jobs SET run_after = now() + $2::interval, last_error = $3 WHERE id = $1", id, delay, reason)
	if err != nil {
		return fmt.Errorf("retry job: %w", err)
	}
	return nil
}

func (q jobs) Release(ctx context.Context, id string) error {
	if _, err := q.pool.Exec(ctx, "UPDATE jobs SET run_after = now(), attempts = attempts - 1 WHERE id = $1", id); err != nil {
		return fmt.Errorf("release job: %w", err)
	}
	return nil
}
