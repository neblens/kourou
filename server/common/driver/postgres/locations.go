package postgres

import (
	"context"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
)

const locationColumns = "id::text, name, bucket, region, endpoint, created_at"

type locations struct {
	pool *pgxpool.Pool
}

type PlaintextLocation struct{ ID, API, Devices string }

func (r locations) Create(ctx context.Context, d location.Declaration, stored location.StoredPairs) (location.Location, error) {
	rows, err := r.pool.Query(ctx, `INSERT INTO admin.storage_locations (id, name, bucket, region, endpoint, api_credentials, api_wrapped_credentials, devices_credentials, devices_wrapped_credentials)
		VALUES ($1, $2, $3, $4, $5, nullif($6, ''), nullif($7, ''), nullif($8, ''), nullif($9, '')) RETURNING `+locationColumns,
		uuid.NewV7().String(), d.Name, d.Bucket, d.Region, d.Endpoint, stored.API.Plaintext, stored.API.Wrapped, stored.Devices.Plaintext, stored.Devices.Wrapped)
	if err != nil {
		return location.Location{}, fmt.Errorf("create storage location: %w", err)
	}
	created, err := one[location.Location](rows, location.ErrNotFound)
	if isUniqueViolation(err) {
		return location.Location{}, location.ErrNameTaken
	}
	return created, err
}

func (r locations) List(ctx context.Context, after string, limit int) ([]location.Location, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+locationColumns+" FROM admin.storage_locations WHERE id > $1 ORDER BY id LIMIT $2", startAfter(after, firstID), limit)
	if err != nil {
		return nil, fmt.Errorf("list storage locations: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[location.Location])
	if err != nil {
		return nil, fmt.Errorf("list storage locations: %w", err)
	}
	return list, nil
}

func (r locations) SetCredentials(ctx context.Context, name string, stored location.StoredPairs) (location.Location, error) {
	args, sets := []any{name}, []string{}
	for _, pair := range []struct {
		process string
		stored  *location.Stored
	}{{"api", stored.API}, {"devices", stored.Devices}} {
		if pair.stored == nil {
			continue
		}
		args = append(args, pair.stored.Plaintext, pair.stored.Wrapped)
		sets = append(sets, fmt.Sprintf("%[1]s_credentials = nullif($%[2]d, ''), %[1]s_wrapped_credentials = nullif($%[3]d, '')", pair.process, len(args)-1, len(args)))
	}
	rows, err := r.pool.Query(ctx, "UPDATE admin.storage_locations SET "+strings.Join(sets, ", ")+" WHERE name = $1 RETURNING "+locationColumns, args...)
	if err != nil {
		return location.Location{}, fmt.Errorf("set storage location credentials: %w", err)
	}
	return one[location.Location](rows, location.ErrNotFound)
}

func (r locations) Delete(ctx context.Context, name string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := tx.Exec(ctx, "SELECT 1 FROM admin.storage_locations WHERE name = $1 FOR UPDATE", name)
		if err != nil {
			return fmt.Errorf("lock storage location: %w", err)
		}
		if locked.RowsAffected() == 0 {
			return location.ErrNotFound
		}
		holding, err := locationOrganizations(ctx, tx, `SELECT u.id::text, coalesce(o.name, '') FROM api.storage_location_organizations($1) u(id)
			LEFT JOIN admin.organizations o ON o.id = u.id ORDER BY o.name, u.id`, name)
		if err != nil {
			return err
		}
		attached, err := locationOrganizations(ctx, tx, "SELECT id::text, name FROM admin.organizations WHERE storage_location = $1 ORDER BY name, id", name)
		if err != nil {
			return err
		}
		if len(holding)+len(attached) > 0 {
			return location.InUse(holding, attached)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM admin.storage_locations WHERE name = $1", name); err != nil {
			return fmt.Errorf("delete storage location: %w", err)
		}
		return nil
	})
}

func locationOrganizations(ctx context.Context, tx pgx.Tx, query, name string) ([]location.Organization, error) {
	rows, err := tx.Query(ctx, query, name)
	if err != nil {
		return nil, fmt.Errorf("list organizations of storage location: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[location.Organization])
	if err != nil {
		return nil, fmt.Errorf("list organizations of storage location: %w", err)
	}
	return list, nil
}

func (db *DB) StorageLocationNames(ctx context.Context) ([]location.Named, error) {
	rows, err := db.pool.Query(ctx, "SELECT id::text, name FROM admin.storage_location_names()")
	if err != nil {
		return nil, fmt.Errorf("list storage location names: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[location.Named])
	if err != nil {
		return nil, fmt.Errorf("list storage location names: %w", err)
	}
	return list, nil
}

func (r locations) HasWrapped(ctx context.Context) (bool, error) {
	var found bool
	if err := r.pool.QueryRow(ctx, "SELECT admin.has_wrapped_locations()").Scan(&found); err != nil {
		return false, fmt.Errorf("find wrapped storage location credentials: %w", err)
	}
	return found, nil
}

type places struct {
	pool     *pgxpool.Pool
	function string
}

func (p places) Place(ctx context.Context, name string) (location.Place, error) {
	rows, err := p.pool.Query(ctx, "SELECT bucket, region, endpoint, coalesce(credentials, ''), coalesce(wrapped_credentials, '') FROM "+p.function+"($1)", name)
	if err != nil {
		return location.Place{}, fmt.Errorf("find storage location: %w", err)
	}
	return one[location.Place](rows, model.ErrLocationGone)
}

func (db *DB) PlaintextLocations(ctx context.Context) ([]PlaintextLocation, error) {
	rows, err := db.pool.Query(ctx, "SELECT id::text, coalesce(api_credentials, ''), coalesce(devices_credentials, '') FROM admin.storage_locations WHERE api_credentials IS NOT NULL OR devices_credentials IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("list plaintext storage location credentials: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PlaintextLocation])
	if err != nil {
		return nil, fmt.Errorf("list plaintext storage location credentials: %w", err)
	}
	return list, nil
}

func (db *DB) WrapLocations(ctx context.Context, plaintext []PlaintextLocation, wrap func(context.Context, []byte) (string, error)) error {
	for _, l := range plaintext {
		for _, pair := range []struct{ process, plain string }{{"api", l.API}, {"devices", l.Devices}} {
			if pair.plain == "" {
				continue
			}
			wrapped, err := wrap(ctx, []byte(pair.plain))
			if err != nil {
				return fmt.Errorf("storage location %s: %w", l.ID, err)
			}
			statement := fmt.Sprintf("UPDATE admin.storage_locations SET %[1]s_wrapped_credentials = $3, %[1]s_credentials = NULL WHERE id = $1 AND %[1]s_credentials = $2", pair.process)
			if _, err := db.pool.Exec(ctx, statement, l.ID, pair.plain, wrapped); err != nil {
				return fmt.Errorf("wrap storage location credentials: %w", err)
			}
		}
	}
	return nil
}
