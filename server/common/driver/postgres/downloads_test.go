package postgres

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
)

func TestDownloadedBytesPostgresRefusesAreReportedAsNotWritten(t *testing.T) {
	db, _ := migratedDatabase(t)
	refused := map[model.MonthlyDownload]int64{{OrganizationID: "not-a-uuid", Month: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)}: 1}

	err := db.Downloads().AddDownloadedBytes(context.Background(), refused)

	if !errors.Is(err, model.ErrNotWritten) {
		t.Fatalf("error = %v, want one wrapping model.ErrNotWritten", err)
	}
}

func TestASaveRefusedOnATagWritesNoOrganizationBytesEither(t *testing.T) {
	db, _ := migratedDatabase(t)
	ctx := context.Background()
	org, month := uuid.NewV7().String(), time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	refused := map[model.MonthlyDownload]int64{
		{OrganizationID: org, Month: month}:                                  5,
		{OrganizationID: "not-a-uuid", Key: "org", Value: "a", Month: month}: 5,
	}

	err := db.Downloads().AddDownloadedBytes(ctx, refused)

	var saved int64
	if scanErr := db.pool.QueryRow(ctx, "SELECT api.downloaded_bytes($1, $2)", org, month).Scan(&saved); scanErr != nil {
		t.Fatal(scanErr)
	}
	if !errors.Is(err, model.ErrNotWritten) || saved != 0 {
		t.Fatalf("error = %v, then %d organization bytes saved, want model.ErrNotWritten and none", err, saved)
	}
}
