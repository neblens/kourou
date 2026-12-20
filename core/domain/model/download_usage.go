package model

import (
	"context"
	"fmt"
	"time"

	"github.com/neblens/kourou/core/domain/organization"
)

type MonthlyDownload struct {
	OrganizationID string
	Key, Value     string
	Month          time.Time
}

type DownloadUsageReader interface {
	DownloadUsage(ctx context.Context, organizationID string, month time.Time) (limit, downloaded int64, err error)
}

type DownloadLimitError struct {
	Limit, Downloaded int64
	ResetsAt          time.Time
}

func (e *DownloadLimitError) Error() string {
	return fmt.Sprintf("%s: limit of %d bytes, %d downloaded", ErrDownloadLimit, e.Limit, e.Downloaded)
}

func (e *DownloadLimitError) Unwrap() error { return ErrDownloadLimit }

func (e *DownloadLimitError) RetryAfter() time.Duration { return time.Until(e.ResetsAt) }

func CheckDownloadLimit(ctx context.Context, repo DownloadUsageReader, organizationID string, now time.Time, unsaved int64) error {
	if !ValidID(organizationID) {
		return ErrNotFound
	}
	month := organization.MonthOf(now)
	limit, saved, err := repo.DownloadUsage(ctx, organizationID, month)
	downloaded := saved + unsaved
	if err != nil || limit == organization.Unlimited || downloaded < limit {
		return err
	}
	return &DownloadLimitError{Limit: limit, Downloaded: downloaded, ResetsAt: month.AddDate(0, 1, 0)}
}
