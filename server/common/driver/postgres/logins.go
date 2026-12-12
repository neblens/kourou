package postgres

import (
	"context"
	"fmt"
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
