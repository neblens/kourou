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

type Rate struct {
	burst    int
	interval time.Duration
}

func parseRate(s string) (Rate, error) {
	rate, err := organization.ParseRateOrOff(s)
	if err != nil || rate == nil {
		return Rate{}, err
	}
	return limitOf(*rate), nil
}

func limitOf(r organization.Rate) Rate {
	return Rate{r.Requests, time.Duration(r.PeriodSeconds) * time.Second / time.Duration(r.Requests)}
}

type Tier struct {
	Name string
	Rate Rate
}

type Budget struct {
	Tier Tier
	ID   string
}

func OrganizationTier(family string, r organization.Rate) Tier {
	return Tier{"org-" + family + ":" + r.String(), limitOf(r)}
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

type arrival struct {
	key  string
	rate Rate
	next time.Time
}

func (l *Limiter) Allow(now time.Time, budgets ...Budget) time.Duration {
	arrivals := make([]arrival, 0, len(budgets))
	for _, b := range budgets {
		if b.Tier.Rate.burst > 0 {
			arrivals = append(arrivals, arrival{key: b.Tier.Name + ":" + b.ID, rate: b.Tier.Rate})
		}
	}
	if len(arrivals) == 0 {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.swept) >= limiterSweepInterval {
		l.sweep(now)
	}
	var wait time.Duration
	for i, a := range arrivals {
		tat := l.arrivals[a.key]
		if tat.Before(now) {
			tat = now
		}
		arrivals[i].next = tat.Add(a.rate.interval)
		wait = max(wait, arrivals[i].next.Sub(now)-a.rate.interval*time.Duration(a.rate.burst))
	}
	if wait > 0 {
		return wait
	}
	for _, a := range arrivals {
		l.arrivals[a.key] = a.next
	}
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

func (l *Limiter) Refuse(w http.ResponseWriter, r *http.Request, budgets ...Budget) bool {
	retryAfter := l.Allow(time.Now(), budgets...)
	if retryAfter == 0 {
		return false
	}
	SetRetryAfter(w, retryAfter)
	Fail(w, r, errRateLimited)
	return true
}
