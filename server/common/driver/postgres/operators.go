package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/operator"
)

const (
	operatorColumns = "name, fingerprint, created_at, revoked_at"
	operatorRevoked = "KO001"
)

type operators struct {
	pool *pgxpool.Pool
}

func (r operators) Register(ctx context.Context, name, fingerprint string) (operator.Operator, error) {
	return registerOperator(ctx, r.pool, name, fingerprint)
}

func registerOperator(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, name, fingerprint string) (operator.Operator, error) {
	rows, err := q.Query(ctx, "SELECT "+operatorColumns+" FROM admin.register_operator($1, $2)", name, fingerprint)
	if err != nil {
		return operator.Operator{}, fmt.Errorf("register operator %s: %w", name, err)
	}
	o, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[operator.Operator])
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case operatorRevoked:
			return operator.Operator{}, operator.ErrRevoked
		case uniqueViolation:
			return operator.Operator{}, operator.ErrConflict
		}
	}
	if err != nil {
		return operator.Operator{}, fmt.Errorf("register operator %s: %w", name, err)
	}
	return o, nil
}

func (r operators) List(ctx context.Context, after string, limit int) ([]operator.Operator, error) {
	var since time.Time
	if after != "" {
		err := r.pool.QueryRow(ctx, "SELECT created_at FROM admin.operators WHERE fingerprint = $1", after).Scan(&since)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, operator.ErrUnknownAfter
		}
		if err != nil {
			return nil, fmt.Errorf("find operator %s: %w", after, err)
		}
	}
	rows, err := r.pool.Query(ctx, "SELECT "+operatorColumns+" FROM admin.operators WHERE (created_at, fingerprint) > ($1, $2) ORDER BY created_at, fingerprint LIMIT $3", since, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list operators: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[operator.Operator])
	if err != nil {
		return nil, fmt.Errorf("list operators: %w", err)
	}
	return list, nil
}

func (r operators) Revoke(ctx context.Context, name, callerFingerprint string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+operatorColumns+" FROM admin.operators WHERE fingerprint = $2 OR (name = $1 AND revoked_at IS NULL) ORDER BY fingerprint FOR UPDATE", name, callerFingerprint)
		if err != nil {
			return fmt.Errorf("lock operators: %w", err)
		}
		locked, err := pgx.CollectRows(rows, pgx.RowToStructByPos[operator.Operator])
		if err != nil {
			return fmt.Errorf("lock operators: %w", err)
		}
		callerIndex := slices.IndexFunc(locked, func(o operator.Operator) bool { return o.Fingerprint == callerFingerprint })
		if callerIndex < 0 || locked[callerIndex].RevokedAt != nil {
			return operator.ErrUnauthenticated
		}
		targetIndex := slices.IndexFunc(locked, func(o operator.Operator) bool { return o.Name == name && o.RevokedAt == nil })
		switch {
		case targetIndex < 0:
			return operator.ErrNotFound
		case targetIndex == callerIndex:
			return operator.ErrSelfRevoke
		}
		if _, err := tx.Exec(ctx, "UPDATE admin.operators SET revoked_at = now() WHERE fingerprint = $1", locked[targetIndex].Fingerprint); err != nil {
			return fmt.Errorf("revoke operator %s: %w", name, err)
		}
		return nil
	})
}

func (r operators) Renew(ctx context.Context, name, callerFingerprint, newFingerprint string) (operator.Operator, error) {
	var renewed operator.Operator
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var callerName string
		err := tx.QueryRow(ctx, "UPDATE admin.operators SET revoked_at = now() WHERE fingerprint = $1 AND revoked_at IS NULL RETURNING name", callerFingerprint).Scan(&callerName)
		if errors.Is(err, pgx.ErrNoRows) {
			return operator.ErrUnauthenticated
		}
		if err != nil {
			return fmt.Errorf("revoke operator %s: %w", name, err)
		}
		if callerName != name {
			return operator.ErrNotSelf
		}
		renewed, err = registerOperator(ctx, tx, name, newFingerprint)
		return err
	})
	return renewed, err
}

func (r operators) Active(ctx context.Context, fingerprint string) (bool, error) {
	var active bool
	if err := r.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM admin.operators WHERE fingerprint = $1 AND revoked_at IS NULL)", fingerprint).Scan(&active); err != nil {
		return false, fmt.Errorf("check operator: %w", err)
	}
	return active, nil
}
