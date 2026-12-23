package organization

import (
	"context"
	"time"
)

type Budget struct {
	Name string
	Rate Rate
}

type Budgets interface {
	Spend(ctx context.Context, budgets []Budget) (time.Duration, error)
	ForgetRefilled(ctx context.Context) error
}
