package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/organization"
)

type rateBudgets struct {
	pool *pgxpool.Pool
}

func (r rateBudgets) Spend(ctx context.Context, budgets []organization.Budget) (time.Duration, error) {
	if len(budgets) == 0 {
		return 0, nil
	}
	names, requests, intervals := make([]string, len(budgets)), make([]int, len(budgets)), make([]time.Duration, len(budgets))
	for i, b := range budgets {
		names[i], requests[i], intervals[i] = b.Name, b.Rate.Requests, b.Rate.Interval()
	}
	var wait time.Duration
	if err := r.pool.QueryRow(ctx, "SELECT api.spend_rate_budgets($1, $2, $3)", names, requests, intervals).Scan(&wait); err != nil {
		return 0, fmt.Errorf("spend rate budgets: %w", err)
	}
	return wait, nil
}

func (r rateBudgets) ForgetRefilled(ctx context.Context) error {
	_, err := r.pool.Exec(ctx, "DELETE FROM rate_budgets WHERE name IN (SELECT name FROM rate_budgets WHERE full_at <= clock_timestamp() FOR UPDATE SKIP LOCKED)")
	if err != nil {
		return fmt.Errorf("forget refilled rate budgets: %w", err)
	}
	return nil
}
