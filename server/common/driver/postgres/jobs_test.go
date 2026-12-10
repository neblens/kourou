package postgres

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/job"
)

func newQueue(t *testing.T) (*DB, job.Queue) {
	t.Helper()
	db, _ := migratedDatabase(t)
	return db, db.Jobs()
}

func enqueueJob(t *testing.T, db *DB, kind string) job.Job {
	t.Helper()
	return enqueueJobOf(t, db, kind, defaultOrganisation(t, db))
}

func enqueueJobOf(t *testing.T, db *DB, kind, organisationID string) job.Job {
	t.Helper()
	ctx := context.Background()
	j := job.Job{ID: uuid.NewV7().String(), OrganisationID: organisationID, Kind: kind, Payload: json.RawMessage(`{}`)}
	if err := pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error { return enqueue(ctx, tx, j) }); err != nil {
		t.Fatal(err)
	}
	return j
}

func claim(t *testing.T, queue job.Queue, kind string, lease time.Duration) (job.Job, bool) {
	t.Helper()
	j, ok, err := queue.Claim(context.Background(), []string{kind}, lease)
	if err != nil {
		t.Fatal(err)
	}
	return j, ok
}

func TestConcurrentClaimsNeverReturnTheSameJob(t *testing.T) {
	db, queue := newQueue(t)
	enqueueJob(t, db, "purge-files")

	var wg sync.WaitGroup
	claimed := make(chan job.Job, 5)
	for range 5 {
		wg.Go(func() {
			if j, ok := claim(t, queue, "purge-files", time.Minute); ok {
				claimed <- j
			}
		})
	}
	wg.Wait()
	close(claimed)

	if n := len(claimed); n != 1 {
		t.Fatalf("claims returning the job = %d, want 1", n)
	}
}

func TestAnOrganisationRunsAtMostItsLimitOfJobsAtOnceLeavingTheRestToOthers(t *testing.T) {
	db, queue := newQueue(t)
	busy, other := defaultOrganisation(t, db), uuid.NewV7().String()
	for range job.MaxRunningPerOrganisation + 1 {
		enqueueJobOf(t, db, "notify-upload", busy)
	}
	enqueueJobOf(t, db, "notify-upload", other)

	var wg sync.WaitGroup
	claimed := make(chan job.Job, 5)
	for range 5 {
		wg.Go(func() {
			if j, ok := claim(t, queue, "notify-upload", time.Minute); ok {
				claimed <- j
			}
		})
	}
	wg.Wait()
	close(claimed)

	running := map[string]int{}
	for j := range claimed {
		running[j.OrganisationID]++
	}
	if want := map[string]int{busy: job.MaxRunningPerOrganisation, other: 1}; !reflect.DeepEqual(running, want) {
		t.Fatalf("running jobs per organisation = %v, want %v", running, want)
	}
}

func TestLeasedJobIsClaimedAgainOnlyOnceItsLeaseExpires(t *testing.T) {
	db, queue := newQueue(t)
	enqueueJob(t, db, "purge-files")
	expired := enqueueJob(t, db, "other")
	claim(t, queue, "purge-files", time.Minute)
	claim(t, queue, "other", 0)

	_, leased := claim(t, queue, "purge-files", time.Minute)
	again, reclaimed := claim(t, queue, "other", time.Minute)

	if leased || !reclaimed || again.ID != expired.ID || again.Attempts != 2 {
		t.Fatalf("leased claimed = %v, expired reclaimed = %v (%+v), want false, then %s on attempt 2", leased, reclaimed, again, expired.ID)
	}
}

func TestRetriedJobIsNotClaimedBeforeItsDelay(t *testing.T) {
	db, queue := newQueue(t)
	ctx := context.Background()
	enqueued := enqueueJob(t, db, "purge-files")
	claim(t, queue, "purge-files", time.Minute)
	if err := queue.Retry(ctx, enqueued.ID, time.Hour, "storage down"); err != nil {
		t.Fatal(err)
	}

	_, early := claim(t, queue, "purge-files", time.Minute)
	if err := queue.Retry(ctx, enqueued.ID, 0, "storage down"); err != nil {
		t.Fatal(err)
	}
	due, ok := claim(t, queue, "purge-files", time.Minute)

	if early || !ok || due.ID != enqueued.ID {
		t.Fatalf("claimed before delay = %v, claimed once due = %v (%+v), want false then %s", early, ok, due, enqueued.ID)
	}
}

func TestReleasedJobIsClaimedAtOnceWithoutCountingTheAttempt(t *testing.T) {
	db, queue := newQueue(t)
	enqueued := enqueueJob(t, db, "purge-files")
	claim(t, queue, "purge-files", time.Hour)
	if err := queue.Release(context.Background(), enqueued.ID); err != nil {
		t.Fatal(err)
	}

	again, ok := claim(t, queue, "purge-files", time.Minute)

	if !ok || again.ID != enqueued.ID || again.Attempts != 1 {
		t.Fatalf("claimed after release = %v (%+v), want %s on attempt 1", ok, again, enqueued.ID)
	}
}

func TestConsumerNeverClaimsAKindItDoesNotHandle(t *testing.T) {
	db, queue := newQueue(t)
	enqueueJob(t, db, "other")

	_, ok := claim(t, queue, "purge-files", time.Minute)

	if ok {
		t.Fatal("purge consumer claimed a job of another kind")
	}
}
