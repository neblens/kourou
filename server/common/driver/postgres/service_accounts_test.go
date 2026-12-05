package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func TestRegisteredKeyIsNeverStoredInClear(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	o, err := db.Organisations().Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}

	s, key, err := serviceaccount.Register(ctx, db.ServiceAccounts(), o.ID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}

	var row string
	if err := db.pool.QueryRow(ctx, "SELECT row_to_json(s)::text FROM service_accounts s WHERE id = $1", s.ID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row, strings.TrimPrefix(key, "kou_")) {
		t.Fatalf("stored row %s contains the key", row)
	}
}
