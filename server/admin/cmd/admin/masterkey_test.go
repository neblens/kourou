package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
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

func TestMasterKeyRewrapRewrapsEveryBuildKeyAndSubscriptionSecretAndLeavesPlaintextOnesAlone(t *testing.T) {
	ctx := context.Background()
	db := migratedTestDB(t)
	masterKey, cfg := transittest.NewKeys(t)
	org, err := db.Organizations().Create(ctx, "org-"+strings.ToLower(rand.Text()))
	if err != nil {
		t.Fatal(err)
	}
	models, subscriptions := db.Models(lognoop.NewLoggerProvider(), 10), db.Subscriptions(10)
	m, err := model.CreateModel(ctx, models, org.ID, "detector", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8", "fp16"}}}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := model.CreateVersion(ctx, models, org.ID, m.ID, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	wrappedDataKey, err := masterKey.NewDataKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dataKey, err := masterKey.Unwrap(ctx, wrappedDataKey)
	if err != nil {
		t.Fatal(err)
	}
	encryptedBuild := newBuild(t, models, org.ID, model.FileRef{ModelID: m.ID, VersionID: v.ID}, "int8", wrappedDataKey)
	plainBuild := newBuild(t, models, org.ID, model.FileRef{ModelID: m.ID, VersionID: v.ID}, "fp16", "")
	wrappedSecret, err := masterKey.Wrap(ctx, []byte("webhook-secret"))
	if err != nil {
		t.Fatal(err)
	}
	encryptedSubscription, err := subscriptions.Create(ctx, org.ID, "https://a.example.com/hook", "", wrappedSecret, 10)
	if err != nil {
		t.Fatal(err)
	}
	plainSubscription, err := subscriptions.Create(ctx, org.ID, "https://b.example.com/hook", "plain-secret", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := transittest.Rotate(cfg); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	printf := func(format string, args ...any) { fmt.Fprintf(&out, format, args...) }

	err = rewrap(masterKey)(ctx, printf, db)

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
	encryptedSub, plainSub := storedSubscription(t, subscriptions, org.ID, encryptedSubscription.ID), storedSubscription(t, subscriptions, org.ID, plainSubscription.ID)
	got := rewrapOutcome{out.String(), unwrap(encrypted.DataKey), plain.DataKey, unwrap(encryptedSub.WrappedSecret), plainSub.Secret, plainSub.WrappedSecret}
	want := rewrapOutcome{"rewrapped: 1 build keys, 1 subscription secrets\n", string(dataKey), "", "webhook-secret", "plain-secret", ""}
	if got != want {
		t.Fatalf("rewrap = %+v, want %+v", got, want)
	}
}

func TestMasterKeyRewrapReportsAValueTheKeyServiceCannotReadAndStillRewrapsTheOthers(t *testing.T) {
	ctx := context.Background()
	db := migratedTestDB(t)
	masterKey, cfg := transittest.NewKeys(t)
	org, err := db.Organizations().Create(ctx, "org-"+strings.ToLower(rand.Text()))
	if err != nil {
		t.Fatal(err)
	}
	models := db.Models(lognoop.NewLoggerProvider(), 10)
	m, err := model.CreateModel(ctx, models, org.ID, "detector", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8", "fp16"}}}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := model.CreateVersion(ctx, models, org.ID, m.ID, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	wrappedDataKey, err := masterKey.NewDataKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := newBuild(t, models, org.ID, model.FileRef{ModelID: m.ID, VersionID: v.ID}, "int8", "vault:v1:bm90IGEgd3JhcHBlZCBrZXk=")
	readable := newBuild(t, models, org.ID, model.FileRef{ModelID: m.ID, VersionID: v.ID}, "fp16", wrappedDataKey)
	if err := transittest.Rotate(cfg); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	printf := func(format string, args ...any) { fmt.Fprintf(&out, format, args...) }

	err = rewrap(masterKey)(ctx, printf, db)

	if err == nil || !strings.Contains(err.Error(), "build "+corrupt.BuildID) || !errors.Is(err, model.ErrUnreadable) {
		t.Fatalf("rewrap = %v, want an error naming build %s as unreadable", err, corrupt.BuildID)
	}
	if want := "rewrapped: 1 build keys, 0 subscription secrets\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
	if rewrapped := pendingFile(t, models, readable).DataKey; !strings.HasPrefix(rewrapped, "vault:v2:") {
		t.Fatalf("readable build key = %q, want it rewrapped to version 2", rewrapped)
	}
}

func migratedTestDB(t *testing.T) *postgres.DB {
	t.Helper()
	db := emptyTestDB(t)
	if _, err := db.Up(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	return db
}

func emptyTestDB(t *testing.T) *postgres.DB {
	t.Helper()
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
	t.Cleanup(db.Close)
	return db
}

func newBuild(t *testing.T, models model.Repository, organizationID string, f model.FileRef, quantization, dataKey string) model.FileRef {
	t.Helper()
	f.BuildID = uuid.NewV7().String()
	b := model.Build{Runtime: "onnxruntime", Quantization: quantization, SHA256: strings.Repeat("0", 64), Size: 1, DataKey: dataKey}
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
