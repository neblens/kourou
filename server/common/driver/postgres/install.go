package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/subscription"
)

type installs struct {
	pool *pgxpool.Pool
}

func (i installs) SchemaVersion(ctx context.Context) (string, error) {
	var version string
	if err := i.pool.QueryRow(ctx, "SELECT coalesce(max(version), '') FROM "+history).Scan(&version); err != nil {
		return "", fmt.Errorf("read the schema version: %w", err)
	}
	return version, nil
}

func (i installs) Counts(ctx context.Context) (install.Counts, error) {
	var c install.Counts
	err := i.pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM admin.organizations), models, uploads, pending_notifications FROM api.install_counts()").
		Scan(&c.Organizations, &c.Models, &c.Uploads, &c.PendingNotifications)
	if err != nil {
		return install.Counts{}, fmt.Errorf("count the install: %w", err)
	}
	return c, nil
}

func (i installs) Lateness(ctx context.Context, before time.Time) (install.Lateness, error) {
	var l install.Lateness
	err := i.pool.QueryRow(ctx, "SELECT jobs, failing_purges, uploads, notifications FROM api.install_lateness($1, $2)", before, before.Add(-subscription.KeptFor)).
		Scan(&l.Jobs, &l.FailingPurges, &l.Uploads, &l.Notifications)
	if err != nil {
		return install.Lateness{}, fmt.Errorf("count what is late in the install: %w", err)
	}
	return l, nil
}

var recordInstance = map[string]string{
	"api":     "SELECT admin.record_api_instance($1, $2, $3, $4, $5)",
	"devices": "SELECT admin.record_devices_instance($1, $2, $3, $4)",
	"admin": `WITH purged AS (DELETE FROM admin.install_instances WHERE seen_at < now() - interval '1 day' AND NOT (process = 'admin' AND instance = $1))
		INSERT INTO admin.install_instances (process, instance, version, config, master_key) VALUES ('admin', $1, $2, $3, $4)
		ON CONFLICT (process, instance) DO UPDATE SET version = EXCLUDED.version, config = EXCLUDED.config, master_key = EXCLUDED.master_key, seen_at = now()`,
}

var forgetInstance = map[string]string{
	"api":     "SELECT admin.forget_api_instance($1)",
	"devices": "SELECT admin.forget_devices_instance($1)",
	"admin":   "DELETE FROM admin.install_instances WHERE process = 'admin' AND instance = $1",
}

func (i installs) Record(ctx context.Context, me install.Instance) error {
	query, ok := recordInstance[me.Process]
	if !ok {
		return fmt.Errorf("record the instance: unknown process %q", me.Process)
	}
	args := []any{me.Instance, me.Version, me.Config, me.MasterKey}
	if me.Process == "api" {
		args = append(args, me.Locations)
	}
	if _, err := i.pool.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("record the instance: %w", err)
	}
	return nil
}

func (i installs) Forget(ctx context.Context, me install.Instance) error {
	query, ok := forgetInstance[me.Process]
	if !ok {
		return fmt.Errorf("forget the instance: unknown process %q", me.Process)
	}
	if _, err := i.pool.Exec(ctx, query, me.Instance); err != nil {
		return fmt.Errorf("forget the instance: %w", err)
	}
	return nil
}

func (i installs) Instances(ctx context.Context, seenAfter time.Time) ([]install.Instance, error) {
	rows, err := i.pool.Query(ctx, "SELECT process, instance, version, started_at, seen_at, config, master_key, locations FROM admin.install_instances WHERE seen_at >= $1 ORDER BY process, instance", seenAfter)
	if err != nil {
		return nil, fmt.Errorf("list the instances: %w", err)
	}
	instances, err := pgx.CollectRows(rows, pgx.RowToStructByPos[install.Instance])
	if err != nil {
		return nil, fmt.Errorf("list the instances: %w", err)
	}
	return instances, nil
}
