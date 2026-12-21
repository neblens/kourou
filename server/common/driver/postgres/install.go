package postgres

import (
	"context"
	"fmt"
	"time"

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
