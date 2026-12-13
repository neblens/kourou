package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (db *DB) SetLogin(ctx context.Context, login, role, password string) error {
	verifier, err := scramVerifier(password)
	if err != nil {
		return fmt.Errorf("set login %s: %w", login, err)
	}
	var statements string
	err = db.pool.QueryRow(ctx, `SELECT format(
		CASE WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1) THEN 'ALTER' ELSE 'CREATE' END
		|| ' ROLE %I LOGIN PASSWORD %L; GRANT %I TO %I', $1::text, $3::text, $2::text, $1::text)`,
		login, role, verifier).Scan(&statements)
	if err == nil {
		_, err = db.pool.Exec(ctx, statements)
	}
	if err != nil {
		return fmt.Errorf("set login %s: %w", login, err)
	}
	return nil
}

func (db *DB) CreateRoles(ctx context.Context) error {
	for _, role := range processRoles {
		_, err := db.pool.Exec(ctx, "CREATE ROLE "+pgx.Identifier{role}.Sanitize()+" NOLOGIN")
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && (pgErr.Code == duplicateObject || pgErr.Code == uniqueViolation) {
			continue
		}
		if err != nil {
			return fmt.Errorf("create role %s: %w", role, err)
		}
	}
	return nil
}
