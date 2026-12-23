package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/domain/subscription"
)

type DB struct {
	pool *pgxpool.Pool
}

func Open(ctx context.Context, url, role string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = "api, admin"
	if role != "" {
		cfg.ConnConfig.RuntimeParams["role"] = role
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	return &DB{pool: pool}, nil
}

func (db *DB) Close() { db.pool.Close() }

func (db *DB) Organizations() organization.Repository { return organizations{db.pool} }

func (db *DB) ServiceAccounts() serviceaccount.Repository { return serviceAccounts{db.pool} }

func (db *DB) Operators() operator.Repository { return operators{db.pool} }

func (db *DB) Locations() location.Repository { return locations{db.pool} }

func (db *DB) APIPlaces() location.Places { return places{db.pool, "admin.api_storage_location"} }

func (db *DB) DevicesPlaces() location.Places {
	return places{db.pool, "admin.devices_storage_location"}
}

func (db *DB) Install() install.Repository { return installs{db.pool} }

func (db *DB) Recorder() install.Recorder { return installs{db.pool} }

func (db *DB) Authenticator() serviceaccount.Authenticator { return serviceAccounts{db.pool} }

func (db *DB) ActiveServiceAccounts() serviceaccount.ActiveChecker { return serviceAccounts{db.pool} }

func (db *DB) RateBudgets() organization.Budgets { return rateBudgets{db.pool} }

func (db *DB) Models(logs log.LoggerProvider, defaultMaxPendingNotifications int) model.Repository {
	return models{db.pool, logs.Logger("github.com/neblens/kourou/server/common/driver/postgres"), defaultMaxPendingNotifications}
}

func (db *DB) Jobs() job.Queue { return jobs{db.pool} }

func (db *DB) Subscriptions(defaultMaxPendingNotifications int) subscription.Repository {
	return subscriptions{db.pool, defaultMaxPendingNotifications}
}
