package organization

import (
	"context"
	"errors"
	"time"
)

const monthLayout = "2006-01"

var ErrInvalidMonth = errors.New("invalid month: must be YYYY-MM")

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
	month, err := time.Parse(monthLayout, value)
	if err != nil {
		return time.Time{}, ErrInvalidMonth
	}
	return month, nil
}

func FindUsage(ctx context.Context, repo Repository, id string, month time.Time) (Usage, error) {
	if !ValidID(id) {
		return Usage{}, ErrNotFound
	}
	return repo.UsageByID(ctx, id, month)
}
