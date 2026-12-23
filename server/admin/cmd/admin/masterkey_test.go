package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	lognoop "go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"github.com/neblens/kourou/server/common/driver/postgres"
)

type rewrapOutcome struct {
	output, buildKey, plainBuildKey, secret, plainSecret, plainWrappedSecret string
}

func TestMasterKeyRewrapRewrapsEveryBuildKeySubscriptionSecretAndLocationAndLeavesPlaintextOnesAlone(t *testing.T) {
	ctx := context.Background()
	db := migratedTestDB(t)
	masterKey, cfg := transittest.NewKeys(t)
	models, org, version := newVersion(t, db)
	subscriptions := db.Subscriptions(10)
	wrappedDataKey, err := masterKey.NewDataKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dataKey, err := masterKey.Unwrap(ctx, wrappedDataKey)
	if err != nil {
		t.Fatal(err)
	}
	encryptedBuild := newBuild(t, models, org, version, "int8", wrappedDataKey)
	plainBuild := newBuild(t, models, org, version, "fp16", "")
	wrappedSecret, err := masterKey.Wrap(ctx, []byte("webhook-secret"))
	if err != nil {
		t.Fatal(err)
	}
	encryptedSubscription, err := subscriptions.Create(ctx, org, "https://a.example.com/hook", "", wrappedSecret, 10)
	if err != nil {
		t.Fatal(err)
	}
	plainSubscription, err := subscriptions.Create(ctx, org, "https://b.example.com/hook", "plain-secret", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	declareLocation(t, db, masterKey, "acme-eu")
	if err := transittest.Rotate(cfg); err != nil {
		t.Fatal(err)
	}

	out, err := output(db, rewrap(masterKey))

	if err != nil {
		t.Fatal(err)
	}
	if err := transittest.RetireOldVersions(cfg); err != nil {
		t.Fatal(err)
	}
	unwrap := func(wrapped string) string {
		plain, err := masterKey.Unwrap(ctx, wrapped)
		if err != nil {
			t.Fatalf("unwrap %q after retiring the old versions: %v", wrapped, err)
		}
		return string(plain)
	}
	encrypted, plain := pendingFile(t, models, encryptedBuild), pendingFile(t, models, plainBuild)
	encryptedSub, plainSub := storedSubscription(t, subscriptions, org, encryptedSubscription.ID), storedSubscription(t, subscriptions, org, plainSubscription.ID)
	got := rewrapOutcome{out, unwrap(encrypted.DataKey), plain.DataKey, unwrap(encryptedSub.WrappedSecret), plainSub.Secret, plainSub.WrappedSecret}
	want := rewrapOutcome{"rewrapped: 1 build keys, 1 subscription secrets, 2 storage location key pairs\n", string(dataKey), "", "webhook-secret", "plain-secret", ""}
	if got != want {
		t.Fatalf("rewrap = %+v, want %+v", got, want)
	}
}

func TestMasterKeyRewrapReportsAValueTheKeyServiceCannotReadAndStillRewrapsTheOthers(t *testing.T) {
	ctx := context.Background()
	db := migratedTestDB(t)
	masterKey, cfg := transittest.NewKeys(t)
	models, org, version := newVersion(t, db)
	wrappedDataKey, err := masterKey.NewDataKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := newBuild(t, models, org, version, "int8", "vault:v1:bm90IGEgd3JhcHBlZCBrZXk=")
	readable := newBuild(t, models, org, version, "fp16", wrappedDataKey)
	if err := transittest.Rotate(cfg); err != nil {
		t.Fatal(err)
	}

	out, err := output(db, rewrap(masterKey))

	if err == nil || !strings.Contains(err.Error(), "build "+corrupt.BuildID) || !errors.Is(err, model.ErrUnreadable) {
		t.Fatalf("rewrap = %v, want an error naming build %s as unreadable", err, corrupt.BuildID)
	}
	if want := "rewrapped: 1 build keys, 0 subscription secrets, 0 storage location key pairs\n"; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
	if rewrapped := pendingFile(t, models, readable).DataKey; !strings.HasPrefix(rewrapped, "vault:v2:") {
		t.Fatalf("readable build key = %q, want it rewrapped to version 2", rewrapped)
	}
}

func TestMasterKeyRewrapOnADatabaseWithPendingMigrationsSaysToRunThemFirst(t *testing.T) {
	db := migratedTestDB(t)
	masterKey, _ := transittest.NewKeys(t)
	if _, err := db.Down(context.Background()); err != nil {
		t.Fatal(err)
	}

	out, err := output(db, rewrap(masterKey))

	if want := "migrations are pending: run admin migrate up, or kouadm compose up on a Compose install, then rerun"; out != "" || err == nil || err.Error() != want {
		t.Fatalf("rewrap = %q, %v, want only %q", out, err, want)
	}
}

func newVersion(t *testing.T, db *postgres.DB) (model.Repository, string, model.FileRef) {
	t.Helper()
	ctx := context.Background()
	org, models := newOrganization(t, db), db.Models(lognoop.NewLoggerProvider(), 10)
	m, err := model.CreateModel(ctx, models, org, "detector", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8", "fp16"}}}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := model.CreateVersion(ctx, models, org, m.ID, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	return models, org, model.FileRef{ModelID: m.ID, VersionID: v.ID}
}

func migratedTestDB(t *testing.T) *postgres.DB {
	t.Helper()
	db := emptyTestDB(t)
	if _, err := db.Up(context.Background(), postgres.SkipTestGrants); err != nil {
		t.Fatal(err)
	}
	return db
}

func emptyTestDB(t *testing.T) *postgres.DB {
	t.Helper()
	return openTestDB(t, emptyTestDatabaseURL(t))
}

func emptyTestDatabaseURL(t *testing.T) string {
	t.Helper()
	url, drop, err := postgres.OpenTestDatabase(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return url
}

func openTestDB(t *testing.T, url string) *postgres.DB {
	t.Helper()
	db, err := postgres.Open(context.Background(), url, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func newBuild(t *testing.T, models model.Repository, organizationID string, f model.FileRef, quantization, dataKey string) model.FileRef {
	t.Helper()
	f.BuildID = uuid.NewV7().String()
	b := model.Build{Runtime: "onnxruntime", Quantization: quantization, SHA256: strings.Repeat("0", 64), Size: 1, DataKey: dataKey, Location: model.DefaultLocation}
	u := model.Upload{Size: 1, Object: uuid.NewV7().String(), StorageUploadID: "upload"}
	if err := models.CreateBuild(context.Background(), organizationID, f, b, time.Now().Add(time.Hour), u, organization.Unlimited, model.Idempotency{}); err != nil {
		t.Fatal(err)
	}
	return f
}

func pendingFile(t *testing.T, models model.Repository, f model.FileRef) model.PendingFile {
	t.Helper()
	p, err := models.PendingFile(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func storedSubscription(t *testing.T, subscriptions subscription.Repository, organizationID, id string) subscription.Subscription {
	t.Helper()
	s, err := subscriptions.Get(context.Background(), organizationID, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
