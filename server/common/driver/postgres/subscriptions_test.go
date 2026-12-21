package postgres

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/neblens/kourou/core/domain/subscription"
)

func TestConcurrentSubscriptionsNeverExceedTheOrganizationCap(t *testing.T) {
	db, _ := migratedDatabase(t)
	orgID := defaultOrganization(t, db)

	var wg sync.WaitGroup
	var created atomic.Int32
	for range 5 {
		wg.Go(func() {
			_, err := subscriptionsOf(db).Create(context.Background(), orgID, "https://receiver.example", "secret", "", 1)
			switch {
			case err == nil:
				created.Add(1)
			case !errors.Is(err, subscription.ErrTooManySubscriptions):
				t.Error(err)
			}
		})
	}
	wg.Wait()

	if got := created.Load(); got != 1 {
		t.Fatalf("subscriptions created = %d, want 1", got)
	}
}
