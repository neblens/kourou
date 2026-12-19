package subscription

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"
)

func TestReplayFromBeforeTheLast30DaysIsRefusedNamingTheLimit(t *testing.T) {
	now := time.Now()

	_, err := Replay(context.Background(), nil, "org-1", uuid.NewV7().String(), now.Add(-31*24*time.Hour), now)

	if want := "invalid replay: since must be within the last 30 days"; !errors.Is(err, ErrInvalidReplay) || err.Error() != want {
		t.Fatalf("replay = %v, want %q", err, want)
	}
}

type noKeptNotifications struct{ Repository }

func (noKeptNotifications) Replay(context.Context, string, string, time.Time) (Replayed, error) {
	return Replayed{}, nil
}

func TestReplayFromTheStartOfTheLast30DaysByTheCallersClockIsAccepted(t *testing.T) {
	now := time.Now()

	_, err := Replay(context.Background(), noKeptNotifications{}, "org-1", uuid.NewV7().String(), now.Add(-KeptFor-time.Second), now)

	if err != nil {
		t.Fatalf("replay = %v, want it accepted though the caller's clock runs a second behind", err)
	}
}
