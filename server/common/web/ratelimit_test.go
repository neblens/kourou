package web

import (
	"context"
	"testing"
	"time"
)

func allow(t *testing.T, l *Limiter, rate Rate, now time.Time) time.Duration {
	t.Helper()
	retryAfter, err := l.Allow(context.Background(), "key", rate, now)
	if err != nil {
		t.Fatal(err)
	}
	return retryAfter
}

func parseRate(t *testing.T, s string) Rate {
	t.Helper()
	rate, err := ParseRate(s)
	if err != nil {
		t.Fatal(err)
	}
	return rate
}

func TestLimiterRefillsAfterTheWindow(t *testing.T) {
	l := NewLimiter()
	rate := parseRate(t, "2/m")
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
	rate := parseRate(t, "1/h")
	start := time.Now()
	allow(t, l, rate, start)

	l.Sweep(start.Add(time.Minute))

	if got := allow(t, l, rate, start.Add(time.Minute)); got == 0 {
		t.Fatal("retry after = 0, want the spent budget kept across a sweep")
	}
}

func TestOffRateAlwaysAllows(t *testing.T) {
	l := NewLimiter()
	rate := parseRate(t, "off")
	now := time.Now()
	for range 1000 {
		if got := allow(t, l, rate, now); got != 0 {
			t.Fatalf("retry after = %v, want 0 with the tier off", got)
		}
	}
}
