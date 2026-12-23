package web

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/neblens/kourou/core/domain/organization"
)

const limiterSweepInterval = time.Minute

var errRateLimited = errors.New("too many requests, retry later")

type RateLimitedError struct {
	Wait time.Duration
}

func (e *RateLimitedError) Error() string { return errRateLimited.Error() }

func (e *RateLimitedError) Unwrap() error { return errRateLimited }

func (e *RateLimitedError) RetryAfter() time.Duration { return e.Wait }

type Tier struct {
	Name string
	Rate *organization.Rate
}

func ParseTier(name, setting, value, fallback string) (Tier, error) {
	rate, err := organization.ParseRateOrOff(cmp.Or(value, fallback))
	if err != nil {
		return Tier{}, fmt.Errorf("%s: %w", setting, err)
	}
	return Tier{name, rate}, nil
}

type Limiter struct {
	mu       sync.Mutex
	arrivals map[string]time.Time
	swept    time.Time
}

func NewLimiter() *Limiter {
	return &Limiter{arrivals: map[string]time.Time{}}
}

func (l *Limiter) Allow(now time.Time, tier Tier, id string) time.Duration {
	if tier.Rate == nil {
		return 0
	}
	key := tier.Name + ":" + id
	interval := tier.Rate.Interval()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.swept) >= limiterSweepInterval {
		l.sweep(now)
	}
	tat := l.arrivals[key]
	if tat.Before(now) {
		tat = now
	}
	next := tat.Add(interval)
	if wait := next.Sub(now) - interval*time.Duration(tier.Rate.Requests); wait > 0 {
		return wait
	}
	l.arrivals[key] = next
	return 0
}

func (l *Limiter) sweep(now time.Time) {
	for key, tat := range l.arrivals {
		if !tat.After(now) {
			delete(l.arrivals, key)
		}
	}
	l.swept = now
}

func setRetryAfter(w http.ResponseWriter, wait time.Duration) {
	seconds := max(1, (wait+time.Second-1)/time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
}

func (l *Limiter) Refuse(w http.ResponseWriter, r *http.Request, tier Tier, id string) bool {
	wait := l.Allow(time.Now(), tier, id)
	if wait == 0 {
		return false
	}
	Fail(w, r, &RateLimitedError{wait})
	return true
}
