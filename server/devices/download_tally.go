package devices

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

// shortcut: a crash loses the bytes counted since the last flush, at most one flush interval, write each download through once billing needs exact totals.
type downloadTally struct {
	now   func() time.Time
	mu    sync.Mutex
	bytes map[model.MonthlyDownload]int64
}

func newDownloadTally(now func() time.Time) *downloadTally {
	return &downloadTally{now: now, bytes: map[model.MonthlyDownload]int64{}}
}

func (t *downloadTally) add(organizationID string, tags map[string]string, n int) {
	if n == 0 {
		return
	}
	month := organization.MonthOf(t.now())
	t.mu.Lock()
	defer t.mu.Unlock()
	t.bytes[model.MonthlyDownload{OrganizationID: organizationID, Month: month}] += int64(n)
	for key, value := range tags {
		t.bytes[model.MonthlyDownload{OrganizationID: organizationID, Key: key, Value: value, Month: month}] += int64(n)
	}
}

func (t *downloadTally) unsaved(d model.MonthlyDownload) int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bytes[d]
}

func (t *downloadTally) flush(ctx context.Context, repo downloads) error {
	t.mu.Lock()
	pending := t.bytes
	t.bytes = map[model.MonthlyDownload]int64{}
	t.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	err := repo.AddDownloadedBytes(ctx, pending)
	if err == nil {
		return nil
	}
	// A write that may have committed is dropped, since an undercount beats billing bytes twice.
	if !errors.Is(err, model.ErrNotWritten) {
		var lost int64
		for d, n := range pending {
			if d.Key == "" {
				lost += n
			}
		}
		return fmt.Errorf("%d downloaded bytes possibly lost: %w", lost, err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for d, n := range pending {
		t.bytes[d] += n
	}
	return err
}
