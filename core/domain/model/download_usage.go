package model

import (
	"context"
	"fmt"
	"time"

	"github.com/neblens/kourou/core/domain/organisation"
)

type MonthlyDownload struct {
	OrganisationID string
	Month          time.Time
}

type DownloadUsageReader interface {
	DownloadUsage(ctx context.Context, organisationID string, month time.Time) (limit, downloaded int64, err error)
}

type DownloadLimitError struct {
	Limit, Downloaded int64
	ResetsAt          time.Time
}

func (e *DownloadLimitError) Error() string {
	return fmt.Sprintf("%s: limit of %d bytes, %d downloaded", ErrDownloadLimit, e.Limit, e.Downloaded)
}

func (e *DownloadLimitError) Unwrap() error { return ErrDownloadLimit }

func CheckDownloadLimit(ctx context.Context, repo DownloadUsageReader, organisationID string, now time.Time, unsaved int64) error {
	if !ValidID(organisationID) {
		return ErrNotFound
	}
	month := organisation.MonthOf(now)
	limit, saved, err := repo.DownloadUsage(ctx, organisationID, month)
	downloaded := saved + unsaved
	if err != nil || limit == organisation.Unlimited || downloaded < limit {
		return err
	}
	return &DownloadLimitError{Limit: limit, Downloaded: downloaded, ResetsAt: month.AddDate(0, 1, 0)}
}
