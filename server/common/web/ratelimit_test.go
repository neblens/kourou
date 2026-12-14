package web

import (
	"testing"
	"time"
)

func allow(t *testing.T, l *Limiter, rate Rate, now time.Time) time.Duration {
	t.Helper()
	return l.Allow(now, Budget{Tier{"tier", rate}, "key"})
}

func mustRate(t *testing.T, s string) Rate {
	t.Helper()
	rate, err := parseRate(s)
	if err != nil {
		t.Fatal(err)
	}
	return rate
}

func TestLimiterRefillsAfterTheWindow(t *testing.T) {
	l := NewLimiter()
	rate := mustRate(t, "2/m")
	start := time.Now()
	allow(t, l, rate, start)
	allow(t, l, rate, start)

	if got := allow(t, l, rate, start); got != 30*time.Second {
		t.Fatalf("retry after = %v, want 30s once the budget is spent", got)
	}
	if got := allow(t, l, rate, start.Add(time.Minute)); got != 0 {
		t.Fatalf("retry after = %v, want 0 once the window has passed", got)
	}
}

func TestSweepKeepsABudgetStillRefilling(t *testing.T) {
	l := NewLimiter()
	rate := mustRate(t, "1/h")
	start := time.Now()
	allow(t, l, rate, start)

	l.sweep(start.Add(time.Minute))

	if got := allow(t, l, rate, start.Add(time.Minute)); got == 0 {
		t.Fatal("retry after = 0, want the spent budget kept across a sweep")
	}
}

func TestOffRateAlwaysAllows(t *testing.T) {
	l := NewLimiter()
	rate := mustRate(t, "off")
	now := time.Now()
	for range 1000 {
		if got := allow(t, l, rate, now); got != 0 {
			t.Fatalf("retry after = %v, want 0 with the tier off", got)
		}
	}
}

func TestRateOverSeveralUnitsAllowsItsBurstThenSpacesRequests(t *testing.T) {
	l := NewLimiter()
	rate := mustRate(t, "3/2m")
	start := time.Now()
	for range 3 {
		allow(t, l, rate, start)
	}

	if got := allow(t, l, rate, start); got != 40*time.Second {
		t.Fatalf("retry after = %v, want 40s, two minutes spread over 3 requests", got)
	}
}

func TestARefusalByOneBudgetSpendsNoneOfTheOthers(t *testing.T) {
	l := NewLimiter()
	shared := Budget{Tier{"shared", mustRate(t, "1/h")}, "org"}
	spender := Budget{Tier{"own", mustRate(t, "1/h")}, "spender"}
	other := Budget{Tier{"own", mustRate(t, "1/h")}, "other"}
	now := time.Now()
	l.Allow(now, spender, shared)
	if got := l.Allow(now, other, shared); got == 0 {
		t.Fatal("retry after = 0, want the spent shared budget to refuse")
	}

	got := l.Allow(now, other)

	if got != 0 {
		t.Fatalf("retry after = %v, want 0 since the shared refusal spent nothing", got)
	}
}

func TestARefusalWaitsForTheSlowestRefusingBudget(t *testing.T) {
	l := NewLimiter()
	minute := Budget{Tier{"minute", mustRate(t, "1/m")}, "key"}
	hour := Budget{Tier{"hour", mustRate(t, "1/h")}, "key"}
	now := time.Now()
	l.Allow(now, minute, hour)

	got := l.Allow(now, minute, hour)

	if got != time.Hour {
		t.Fatalf("retry after = %v, want 1h, the hourly budget's refill", got)
	}
}
