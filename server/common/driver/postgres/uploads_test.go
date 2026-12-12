package postgres

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

var deadline = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func TestAChunkOfABuildHeldByAnotherIsToldToRetryAfterTheTimeLeftUpToTenSeconds(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	tests := []struct {
		name string
		now  time.Time
		want error
	}{
		{"30 s before the holder's deadline", deadline.Add(-30 * time.Second), &model.ChunkInProgressError{Wait: 10 * time.Second}},
		{"3 s before the holder's deadline", deadline.Add(-3 * time.Second), &model.ChunkInProgressError{Wait: 3 * time.Second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
			if _, err := repo.ClaimChunk(ctx, f, deadline, deadline.Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}

			_, err := repo.ClaimChunk(ctx, f, deadline.Add(time.Hour), tt.now)

			if !reflect.DeepEqual(err, tt.want) {
				t.Fatalf("claim = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAChunkTakesOverABuildOnceItsHolderIsPastItsDeadline(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	f, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := repo.ClaimChunk(ctx, f, deadline, deadline.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	got, err := repo.ClaimChunk(ctx, f, deadline.Add(time.Hour), deadline)

	want := file
	want.HashState, want.ETags = []byte{}, []string{}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("claim = %+v, %v, want %+v", got, err, want)
	}
}

func TestALateReleaseLeavesTheBuildToTheChunkThatTookItOver(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	f, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	takeover := deadline.Add(time.Hour)
	for _, claim := range []struct{ until, now time.Time }{{deadline, deadline.Add(-time.Hour)}, {takeover, deadline}} {
		if _, err := repo.ClaimChunk(ctx, f, claim.until, claim.now); err != nil {
			t.Fatal(err)
		}
	}

	if err := repo.ReleaseChunk(ctx, f, deadline); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.ClaimChunk(ctx, f, takeover.Add(time.Hour), deadline); !reflect.DeepEqual(err, &model.ChunkInProgressError{Wait: 10 * time.Second}) {
		t.Fatalf("claim after a late release = %v, want the build still held", err)
	}
}
