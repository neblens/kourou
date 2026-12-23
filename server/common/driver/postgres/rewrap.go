package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
)

const rewrapPage = 500

type wrappedKey struct {
	ID      string
	Wrapped string
}

type Rewrapped struct{ Builds, Secrets, LocationPairs int }

// shortcut: one Transit call and one UPDATE per value, batch both (Transit batch_input, one UPDATE per page) when an install holds enough builds for the run to take minutes
// A value the key service cannot read is skipped and reported, so it never blocks the rest of the rotation.
func (db *DB) RewrapKeys(ctx context.Context, rewrap func(context.Context, string) (string, error)) (done Rewrapped, err error) {
	var unreadable []error
	if done.Builds, err = db.rewrapColumn(ctx, "build", "builds", "data_key", rewrap, &unreadable); err != nil {
		return done, err
	}
	if done.Secrets, err = db.rewrapColumn(ctx, "subscription", "subscriptions", "wrapped_secret", rewrap, &unreadable); err != nil {
		return done, err
	}
	for _, process := range []string{"api", "devices"} {
		pairs, err := db.rewrapColumn(ctx, process+" credentials of storage location", "admin.storage_locations", process+"_wrapped_credentials", rewrap, &unreadable)
		done.LocationPairs += pairs
		if err != nil {
			return done, err
		}
	}
	return done, errors.Join(unreadable...)
}

func (db *DB) rewrapColumn(ctx context.Context, kind, table, column string, rewrap func(context.Context, string) (string, error), unreadable *[]error) (int, error) {
	rewrapped, last := 0, firstID
	for {
		rows, err := db.pool.Query(ctx, "SELECT id::text, "+column+" FROM "+table+" WHERE "+column+" IS NOT NULL AND id > $1 ORDER BY id LIMIT $2", last, rewrapPage)
		if err != nil {
			return rewrapped, fmt.Errorf("list %s keys: %w", kind, err)
		}
		page, err := pgx.CollectRows(rows, pgx.RowToStructByPos[wrappedKey])
		if err != nil {
			return rewrapped, fmt.Errorf("list %s keys: %w", kind, err)
		}
		for _, k := range page {
			fresh, err := rewrap(ctx, k.Wrapped)
			if errors.Is(err, model.ErrUnreadable) {
				*unreadable = append(*unreadable, fmt.Errorf("%s %s: %w", kind, k.ID, err))
				continue
			}
			if err != nil {
				return rewrapped, fmt.Errorf("%s %s: %w", kind, k.ID, err)
			}
			tag, err := db.pool.Exec(ctx, "UPDATE "+table+" SET "+column+" = $3 WHERE id = $1 AND "+column+" = $2", k.ID, k.Wrapped, fresh)
			if err != nil {
				return rewrapped, fmt.Errorf("save %s %s: %w", kind, k.ID, err)
			}
			rewrapped += int(tag.RowsAffected())
		}
		if len(page) < rewrapPage {
			return rewrapped, nil
		}
		last = page[len(page)-1].ID
	}
}

func (db *DB) HasWrappedKeys(ctx context.Context) (bool, error) {
	var found bool
	if err := db.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM builds WHERE data_key IS NOT NULL) OR EXISTS (SELECT 1 FROM subscriptions WHERE wrapped_secret IS NOT NULL) OR admin.has_wrapped_locations()").Scan(&found); err != nil {
		return false, fmt.Errorf("find wrapped keys: %w", err)
	}
	return found, nil
}
