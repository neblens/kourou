package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/neblens/kourou/server/common/driver/postgres"
)

func throwawayLogin(t *testing.T) string {
	t.Helper()
	login, drop := postgres.NewTestLogin(os.Getenv("TEST_DATABASE_URL"))
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return login
}

func TestMigrateUpSetsOnlyTheLoginsWithAPasswordAndPrintsThemWithoutThePassword(t *testing.T) {
	ctx := context.Background()
	url, drop, err := postgres.OpenTestDatabase(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	db, err := postgres.Open(ctx, url, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	set, unset := throwawayLogin(t), throwawayLogin(t)
	var out strings.Builder
	printf := func(format string, args ...any) { fmt.Fprintf(&out, format, args...) }

	err = up([]login{{set, postgres.APIRole, "api-secret"}, {unset, postgres.DevicesRole, ""}})(ctx, printf, db)

	if want := "no pending migration\nlogin set: " + set + "\n"; err != nil || out.String() != want {
		t.Fatalf("output = %q, %v, want %q", out.String(), err, want)
	}
}
