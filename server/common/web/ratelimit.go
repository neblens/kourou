package web

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const limiterSweepInterval = time.Minute

var errRateLimited = errors.New("too many requests, retry later")

var periods = map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour}

type Rate struct {
	burst    int
	interval time.Duration
}

func parseRate(s string) (Rate, error) {
	if s == "off" {
		return Rate{}, nil
	}
	count, window, _ := strings.Cut(s, "/")
	n, err := strconv.Atoi(count)
	period, ok := parsePeriod(window)
	if err != nil || n <= 0 || !ok || period/time.Duration(n) == 0 {
		return Rate{}, fmt.Errorf("invalid rate %q: want <count>/[<n>]<s|m|h> or off", s)
	}
	return Rate{n, period / time.Duration(n)}, nil
}

func parsePeriod(s string) (time.Duration, bool) {
	if s == "" {
		return 0, false
	}
	unit, ok := periods[s[len(s)-1:]]
	n, err := 1, error(nil)
	if digits := s[:len(s)-1]; digits != "" {
		n, err = strconv.Atoi(digits)
	}
	if !ok || err != nil || n <= 0 || int64(n) > math.MaxInt64/int64(unit) {
		return 0, false
	}
	return time.Duration(n) * unit, true
}

type Tier struct {
	Name string
	Rate Rate
}

func ParseTier(name, setting, value, fallback string) (Tier, error) {
	rate, err := parseRate(cmp.Or(value, fallback))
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

func (l *Limiter) Allow(key string, rate Rate, now time.Time) time.Duration {
	if rate.burst == 0 {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.swept) >= limiterSweepInterval {
		l.sweep(now)
	}
	tat := l.arrivals[key]
	if tat.Before(now) {
		tat = now
	}
	next := tat.Add(rate.interval)
	if wait := next.Sub(now) - rate.interval*time.Duration(rate.burst); wait > 0 {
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

func SetRetryAfter(w http.ResponseWriter, wait time.Duration) {
	seconds := max(1, (wait+time.Second-1)/time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
}

func (l *Limiter) Refuse(w http.ResponseWriter, r *http.Request, tier Tier, id string) bool {
	retryAfter := l.Allow(tier.Name+":"+id, tier.Rate, time.Now())
	if retryAfter == 0 {
		return false
	}
	SetRetryAfter(w, retryAfter)
	Fail(w, r, errRateLimited)
	return true
}
