package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/neblens/kourou/core/domain/job"
)

const limiterSweepInterval = time.Minute

var ErrRateLimited = errors.New("too many requests, retry later")

var periods = map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour}

type Rate struct {
	count  int
	period time.Duration
}

func ParseRate(s string) (Rate, error) {
	if s == "off" {
		return Rate{}, nil
	}
	count, unit, _ := strings.Cut(s, "/")
	n, err := strconv.Atoi(count)
	period, ok := periods[unit]
	if err != nil || n <= 0 || !ok {
		return Rate{}, fmt.Errorf("invalid rate %q: want <count>/<s|m|h> or off", s)
	}
	return Rate{n, period}, nil
}

func ParseRateSetting(name, value, fallback string) (Rate, error) {
	rate, err := ParseRate(cmp.Or(value, fallback))
	if err != nil {
		return Rate{}, fmt.Errorf("%s: %w", name, err)
	}
	return rate, nil
}

type Tier struct {
	Name string
	Rate Rate
}

type Limiter struct {
	mu       sync.Mutex
	arrivals map[string]time.Time
}

func NewLimiter() *Limiter {
	return &Limiter{arrivals: map[string]time.Time{}}
}

func (l *Limiter) Allow(_ context.Context, key string, rate Rate, now time.Time) (time.Duration, error) {
	if rate.count == 0 {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	tat := l.arrivals[key]
	if tat.Before(now) {
		tat = now
	}
	next := tat.Add(rate.period / time.Duration(rate.count))
	if wait := next.Sub(now) - rate.period; wait > 0 {
		return wait, nil
	}
	l.arrivals[key] = next
	return 0, nil
}

func (l *Limiter) Sweep(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, tat := range l.arrivals {
		if !tat.After(now) {
			delete(l.arrivals, key)
		}
	}
}

func (l *Limiter) Refuse(w http.ResponseWriter, r *http.Request, tier Tier, id string) bool {
	retryAfter, err := l.Allow(r.Context(), tier.Name+":"+id, tier.Rate, time.Now())
	if err != nil {
		Fail(w, r, err)
		return true
	}
	if retryAfter == 0 {
		return false
	}
	seconds := max(1, (retryAfter+time.Second-1)/time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
	Fail(w, r, ErrRateLimited)
	return true
}

func SweepLimiters(ctx context.Context, limiters ...*Limiter) {
	job.Every(ctx, limiterSweepInterval, "sweep rate limits", func(context.Context) error {
		now := time.Now()
		for _, l := range limiters {
			l.Sweep(now)
		}
		return nil
	})
}
