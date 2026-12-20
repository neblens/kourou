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

type DownloadUsage struct {
	Tag               Tag
	Limit, Downloaded int64
}

type DownloadUsageReader interface {
	DownloadUsage(ctx context.Context, organizationID string, month time.Time, tags map[string]string) ([]DownloadUsage, error)
}

type DownloadLimitError struct {
	Tag               Tag
	Limit, Downloaded int64
	ResetsAt          time.Time
}

func (e *DownloadLimitError) Error() string {
	subject := ""
	if e.Tag != (Tag{}) {
		subject = " for tag " + e.Tag.Key + "=" + e.Tag.Value
	}
	return fmt.Sprintf("%s%s: limit of %d bytes, %d downloaded", ErrDownloadLimit, subject, e.Limit, e.Downloaded)
}

func (e *DownloadLimitError) Unwrap() error { return ErrDownloadLimit }

func (e *DownloadLimitError) RetryAfter() time.Duration { return time.Until(e.ResetsAt) }

func CheckDownloadLimit(ctx context.Context, repo DownloadUsageReader, organizationID string, tags map[string]string, now time.Time, unsaved func(MonthlyDownload) int64) error {
	if !ValidID(organizationID) {
		return ErrNotFound
	}
	month := organization.MonthOf(now)
	usage, err := repo.DownloadUsage(ctx, organizationID, month, tags)
	if err != nil {
		return err
	}
	for _, u := range usage {
		if u.Limit == organization.Unlimited {
			continue
		}
		if downloaded := u.Downloaded + unsaved(MonthlyDownload{OrganizationID: organizationID, Key: u.Tag.Key, Value: u.Tag.Value, Month: month}); downloaded >= u.Limit {
			return &DownloadLimitError{Tag: u.Tag, Limit: u.Limit, Downloaded: downloaded, ResetsAt: month.AddDate(0, 1, 0)}
		}
	}
	return nil
}
