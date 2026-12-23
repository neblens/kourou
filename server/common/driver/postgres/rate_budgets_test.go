package postgres

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/organization"
)

const clockTolerance = 5 * time.Second

func budget(name string, requests, periodSeconds int) organization.Budget {
	return organization.Budget{Name: name, Rate: organization.Rate{Requests: requests, PeriodSeconds: periodSeconds}}
}

func spend(t *testing.T, db *DB, budgets ...organization.Budget) time.Duration {
	t.Helper()
	wait, err := db.RateBudgets().Spend(context.Background(), budgets)
	if err != nil {
		t.Fatal(err)
	}
	return wait
}

func letPass(t *testing.T, owner *DB, name, elapsed string) {
	t.Helper()
	if _, err := owner.pool.Exec(context.Background(), "UPDATE rate_budgets SET full_at = full_at - $2::interval WHERE name = $1", name, elapsed); err != nil {
		t.Fatal(err)
	}
}

func wantWait(t *testing.T, got, want time.Duration) {
	t.Helper()
	if got > want || got < want-clockTolerance {
		t.Fatalf("wait = %v, want %v, at most %v less", got, want, clockTolerance)
	}
}

func TestABudgetAllowsItsBurstThenSpacesRequests(t *testing.T) {
	owner, url := migratedDatabase(t)
	db := open(t, url, APIRole)
	b := budget("3/2m", 3, 120)
	for i := range b.Rate.Requests {
		if got := spend(t, db, b); got != 0 {
			t.Fatalf("wait of request %d = %v, want 0 within the burst", i+1, got)
		}
	}
	wantWait(t, spend(t, db, b), 40*time.Second)
	letPass(t, owner, b.Name, "40s")

	got := spend(t, db, b)

	if got != 0 {
		t.Fatalf("wait = %v, want 0 once one request has refilled", got)
	}
}

func TestConcurrentRequestsOnTwoReplicasSpendABudgetExactly(t *testing.T) {
	const burst, requests = 20, 100
	_, url := migratedDatabase(t)
	replicas := []*DB{open(t, url, APIRole), open(t, url, APIRole)}
	budgets := []organization.Budget{budget("account", burst, 3600), budget("organization", burst, 3600)}
	reversed := []organization.Budget{budgets[1], budgets[0]}
	waits, errs := make([]time.Duration, requests), make([]error, requests)

	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			waits[i], errs[i] = replicas[i%2].RateBudgets().Spend(context.Background(), [][]organization.Budget{budgets, reversed}[i%2])
		})
	}
	wg.Wait()

	passed := 0
	for i := range requests {
		if errs[i] != nil {
			t.Fatalf("spend: %v", errs[i])
		}
		if waits[i] == 0 {
			passed++
		}
	}
	if passed != burst {
		t.Fatalf("requests passed = %d, want %d", passed, burst)
	}
}

func TestABudgetRefilledWhileARequestWaitsItsTurnLetsItPass(t *testing.T) {
	owner, url := migratedDatabase(t)
	db := open(t, url, APIRole)
	second := budget("second", 1, 1)
	spend(t, db, second)
	counted := holding(t, owner, "SELECT 1 FROM rate_budgets FOR UPDATE")
	var got time.Duration
	waiting := inBackground(func() (err error) {
		got, err = db.RateBudgets().Spend(context.Background(), []organization.Budget{second})
		return err
	})
	waitUntilBlocked(t, owner, 1)
	time.Sleep(second.Rate.Interval())

	if err := counted.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := <-waiting; err != nil || got != 0 {
		t.Fatalf("wait = %v, %v, want 0 since the budget refilled before the request's turn", got, err)
	}
}

func TestARefusalByOneBudgetSpendsNoneOfTheOthers(t *testing.T) {
	_, url := migratedDatabase(t)
	db := open(t, url, APIRole)
	shared, spender, other := budget("shared", 1, 3600), budget("spender", 1, 3600), budget("other", 1, 3600)
	spend(t, db, spender, shared)
	if got := spend(t, db, other, shared); got == 0 {
		t.Fatal("wait = 0, want the spent shared budget to refuse")
	}

	got := spend(t, db, other)

	if got != 0 {
		t.Fatalf("wait = %v, want 0 since the shared refusal spent nothing", got)
	}
}

func TestARefusalWaitsForTheSlowestRefusingBudget(t *testing.T) {
	_, url := migratedDatabase(t)
	db := open(t, url, APIRole)
	minute, hour := budget("minute", 1, 60), budget("hour", 1, 3600)
	spend(t, db, minute, hour)

	got := spend(t, db, minute, hour)

	wantWait(t, got, time.Hour)
}

func TestForgetRefilledKeepsABudgetStillRefilling(t *testing.T) {
	ctx := context.Background()
	owner, url := migratedDatabase(t)
	db := open(t, url, APIRole)
	spend(t, db, budget("refilled", 1, 3600), budget("refilling", 1, 3600))
	letPass(t, owner, "refilled", "1h")

	err := db.RateBudgets().ForgetRefilled(ctx)

	if err != nil {
		t.Fatal(err)
	}
	rows, err := owner.pool.Query(ctx, "SELECT name FROM rate_budgets")
	if err != nil {
		t.Fatal(err)
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"refilling"}; !slices.Equal(kept, want) {
		t.Fatalf("budgets kept = %q, want %q", kept, want)
	}
}

func TestForgetRefilledNeverWaitsForARequestBeingCounted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), clockTolerance)
	defer cancel()
	owner, url := migratedDatabase(t)
	db := open(t, url, APIRole)
	spend(t, db, budget("counted", 1, 3600))
	letPass(t, owner, "counted", "1h")
	holding(t, owner, "SELECT 1 FROM rate_budgets FOR UPDATE")

	err := db.RateBudgets().ForgetRefilled(ctx)

	if err != nil {
		t.Fatalf("ForgetRefilled during a count = %v, want none", err)
	}
}
