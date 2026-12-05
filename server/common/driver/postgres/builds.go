package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
)

const buildColumns = "b.id, b.version_id, b.runtime, b.quantization, b.profile_id::text, b.state, coalesce(b.size, 0), coalesce(b.sha256, ''), b.failure_reason, b.created_at, coalesce(b.object::text, '')"

func (r models) ListBuilds(ctx context.Context, organisationID, modelID, versionID string) ([]model.Build, error) {
	if _, err := r.Version(ctx, organisationID, modelID, versionID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, "SELECT "+buildColumns+" FROM builds b WHERE b.version_id = $1 ORDER BY b.created_at, b.runtime, b.quantization", versionID)
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	builds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Build])
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	return builds, nil
}

func (r models) BuildToExport(ctx context.Context, organisationID, buildID string) (model.Build, model.Version, error) {
	var b model.Build
	var v model.Version
	err := r.pool.QueryRow(ctx, `SELECT b.id, b.runtime, b.quantization, v.id, v.object::text, v.sha256
		FROM builds b JOIN versions v ON v.id = b.version_id JOIN models m ON m.id = v.model_id
		WHERE m.organisation_id = $1 AND b.id = $2 AND b.state = 'pending' AND v.check_state = 'accepted' AND `+versionStored, organisationID, buildID,
	).Scan(&b.ID, &b.Runtime, &b.Quantization, &v.ID, &v.Object, &v.SHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Build{}, model.Version{}, model.ErrNotFound
	}
	if err != nil {
		return model.Build{}, model.Version{}, fmt.Errorf("find build to export: %w", err)
	}
	b.VersionID = v.ID
	return b, v, nil
}

func (r models) RecordBuild(ctx context.Context, organisationID, buildID string, b model.Build) error {
	recorded, err := r.pool.Exec(ctx, `UPDATE builds b SET state = $3, size = nullif($4::bigint, 0), sha256 = nullif($5::text, ''), object = nullif($6::text, '')::uuid, failure_reason = $7
		FROM versions v JOIN models m ON m.id = v.model_id
		WHERE v.id = b.version_id AND m.organisation_id = $1 AND b.id = $2 AND b.state = 'pending'`, organisationID, buildID, b.State, b.Size, b.SHA256, b.Object, b.FailureReason)
	if err != nil {
		return fmt.Errorf("record build: %w", err)
	}
	if recorded.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}
