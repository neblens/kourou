package postgres

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
)

func TestInstallCountsTheOrganizationsModelsUploadsAndPendingNotifyUploadJobs(t *testing.T) {
	ctx := context.Background()
	owner, url := migratedDatabase(t)
	orgID := defaultOrganization(t, owner)
	if _, err := owner.Organizations().Create(ctx, "second"); err != nil {
		t.Fatal(err)
	}
	repo := owner.Models(noop.NewLoggerProvider(), organization.MinPendingNotifications)
	m, err := repo.CreateModel(ctx, orgID, "detector", "detector", onnxBuild, nil, model.Idempotency{})
	if err != nil {
		t.Fatal(err)
	}
	pendingBuild(t, repo, orgID, m.ID, time.Now().Add(time.Hour))
	enqueueJobOf(t, owner, subscription.KindNotifyUpload, orgID)
	enqueueJobOf(t, owner, subscription.KindNotifyUpload, orgID)
	enqueueJobOf(t, owner, model.KindPurgeFiles, orgID)

	counts, err := open(t, url, AdminRole).Install().Counts(ctx)

	if want := (install.Counts{Organizations: 2, Models: 1, Uploads: 1, PendingNotifications: 2}); err != nil || counts != want {
		t.Fatalf("counts = %+v (%v), want %+v", counts, err, want)
	}
}

func TestTheAdminRoleReadsTheLatestMigrationAsTheSchemaVersion(t *testing.T) {
	_, url := migratedDatabase(t)
	names, err := migrationNames()
	if err != nil {
		t.Fatal(err)
	}

	version, err := open(t, url, AdminRole).Install().SchemaVersion(context.Background())

	if want := versionOf(names[len(names)-1]); err != nil || version != want {
		t.Fatalf("schema version = %q (%v), want %q", version, err, want)
	}
}
