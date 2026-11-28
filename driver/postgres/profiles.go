package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/neblens/kourou/domain/job"
	"github.com/neblens/kourou/domain/model"
)

func (r models) CreateProfile(ctx context.Context, organisationID, modelID string, p model.Profile) (model.Profile, error) {
	p.ID = uuid.NewV7().String()
	err := r.pool.QueryRow(ctx, `INSERT INTO profiles (id, model_id, name, runtime, quantization)
		SELECT $3, id, $4, $5, $6 FROM models WHERE id = $2 AND organisation_id = $1 FOR KEY SHARE
		RETURNING created_at`, organisationID, modelID, p.ID, p.Name, p.Runtime, p.Quantization).Scan(&p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Profile{}, model.ErrNotFound
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == uniqueViolation {
		return model.Profile{}, model.ErrProfileExists
	}
	if err != nil {
		return model.Profile{}, fmt.Errorf("create profile: %w", err)
	}
	return p, nil
}

func (r models) ListProfiles(ctx context.Context, organisationID, modelID string) ([]model.Profile, error) {
	if err := r.modelExists(ctx, organisationID, modelID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, "SELECT id, name, runtime, quantization, created_at FROM profiles WHERE model_id = $1 ORDER BY name, created_at, id", modelID)
	if err != nil {
		return nil, fmt.Errorf("list profiles: %w", err)
	}
	profiles, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Profile])
	if err != nil {
		return nil, fmt.Errorf("list profiles: %w", err)
	}
	return profiles, nil
}

func (r models) DeleteProfile(ctx context.Context, organisationID, modelID, profileID string) error {
	deleted, err := r.pool.Exec(ctx, `DELETE FROM profiles p USING models m
		WHERE m.id = p.model_id AND m.organisation_id = $1 AND p.model_id = $2 AND p.id = $3`, organisationID, modelID, profileID)
	if err != nil {
		return fmt.Errorf("delete profile: %w", err)
	}
	if deleted.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

func (r models) ListBuilds(ctx context.Context, organisationID, modelID, versionID string) ([]model.Build, error) {
	if _, err := r.Version(ctx, organisationID, modelID, versionID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, "SELECT id, runtime, quantization, profile_id::text, state, created_at FROM builds WHERE version_id = $1 ORDER BY created_at, runtime, quantization", versionID)
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	builds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Build])
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	return builds, nil
}

func queueBuilds(ctx context.Context, tx pgx.Tx, organisationID, modelID, versionID string) error {
	rows, err := tx.Query(ctx, "SELECT id::text, runtime, quantization FROM profiles WHERE model_id = $1 FOR KEY SHARE", modelID)
	if err != nil {
		return fmt.Errorf("list profiles to build: %w", err)
	}
	profiles, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, Runtime, Quantization string }])
	if err != nil {
		return fmt.Errorf("list profiles to build: %w", err)
	}
	for _, p := range profiles {
		buildID := uuid.NewV7().String()
		_, err := tx.Exec(ctx, "INSERT INTO builds (id, version_id, profile_id, runtime, quantization, state) VALUES ($1, $2, $3, $4, $5, $6)",
			buildID, versionID, p.ID, p.Runtime, p.Quantization, model.BuildPending)
		if err != nil {
			return fmt.Errorf("insert build: %w", err)
		}
		payload, err := json.Marshal(model.ExportRequest{BuildID: buildID})
		if err != nil {
			return fmt.Errorf("encode build to export: %w", err)
		}
		if err := enqueue(ctx, tx, job.Job{ID: uuid.NewV7().String(), OrganisationID: organisationID, Kind: model.KindExportModel, Payload: payload}); err != nil {
			return err
		}
	}
	return nil
}
