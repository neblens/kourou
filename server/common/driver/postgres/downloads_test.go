package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/model"
)

func TestDownloadedBytesPostgresRefusesAreReportedAsNotWritten(t *testing.T) {
	db, _ := migratedDatabase(t)
	refused := map[model.MonthlyDownload]int64{{OrganisationID: "not-a-uuid", Month: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)}: 1}

	err := db.Models(noop.NewLoggerProvider()).AddDownloadedBytes(context.Background(), refused)

	if !errors.Is(err, model.ErrNotWritten) {
		t.Fatalf("error = %v, want one wrapping model.ErrNotWritten", err)
	}
}
