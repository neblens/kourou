package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/neblens/kourou/core/domain/model"
)

func TestTheTableRefusesAHalfSetOrNonPositiveRate(t *testing.T) {
	db, _ := migratedDatabase(t)
	o, err := db.Organizations().Create(t.Context(), "acme", model.DefaultLocation)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		set  string
	}{
		{"count without a period", "read_rate_requests = 10"},
		{"period without a count", "chunk_rate_period_seconds = 60"},
		{"zero count", "write_rate_requests = 0, write_rate_period_seconds = 60"},
		{"zero period", "link_rate_requests = 10, link_rate_period_seconds = 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.pool.Exec(t.Context(), "UPDATE organizations SET "+tt.set+" WHERE id = $1", o.ID)

			if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != checkViolation {
				t.Fatalf("error = %v, want a check violation", err)
			}
		})
	}
}
