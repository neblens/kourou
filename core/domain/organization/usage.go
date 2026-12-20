package organization

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	MonthLayout   = "2006-01"
	maxMonthRange = 12
)

var (
	ErrInvalidMonth      = errors.New("invalid month: must be YYYY-MM")
	errInvalidMonthRange = fmt.Errorf("%w, from no later than to, spanning at most %d months", ErrInvalidMonth, maxMonthRange)
)

type Usage struct {
	OrganizationID  string `json:"organization_id"`
	Name            string `json:"name"`
	Month           string `json:"month"`
	DownloadedBytes int64  `json:"downloaded_bytes"`
	DownloadLimit   int64  `json:"download_limit"`
}

func MonthOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func ParseMonth(value string, now time.Time) (time.Time, error) {
	if value == "" {
		return MonthOf(now), nil
	}
	month, err := time.Parse(MonthLayout, value)
	if err != nil {
		return time.Time{}, ErrInvalidMonth
	}
	return month, nil
}

func ParseMonthRange(from, to string, now time.Time) (first, last time.Time, err error) {
	if last, err = ParseMonth(to, now); err != nil {
		return time.Time{}, time.Time{}, err
	}
	first = last
	if from != "" {
		if first, err = ParseMonth(from, now); err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	if first.After(last) || !last.Before(first.AddDate(0, maxMonthRange, 0)) {
		return time.Time{}, time.Time{}, errInvalidMonthRange
	}
	return first, last, nil
}

func FindUsage(ctx context.Context, repo Repository, id string, month time.Time) (Usage, error) {
	if !ValidID(id) {
		return Usage{}, ErrNotFound
	}
	return repo.UsageByID(ctx, id, month)
}
