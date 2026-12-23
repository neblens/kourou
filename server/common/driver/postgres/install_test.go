package postgres

import (
	"context"
	"testing"
	"time"
	"uuid"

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
	if _, err := owner.Organizations().Create(ctx, "second", model.DefaultLocation); err != nil {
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

func setJob(t *testing.T, db *DB, id, set string) {
	t.Helper()
	if _, err := db.pool.Exec(context.Background(), "UPDATE jobs SET "+set+" WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
}

func TestInstallCountsOnlyWhatIsLateForOverHalfAnHourOrFailingPurgesSparingABusyOrganizationsQueue(t *testing.T) {
	ctx := context.Background()
	owner, url := migratedDatabase(t)
	orgID := defaultOrganization(t, owner)
	enqueueJobOf(t, owner, subscription.KindNotifyUpload, orgID)
	if _, ok := claim(t, owner.Jobs(), subscription.KindNotifyUpload, time.Hour); !ok {
		t.Fatal("no job to claim")
	}
	enqueueJobOf(t, owner, subscription.KindNotifyUpload, orgID)
	setJob(t, owner, enqueueJobOf(t, owner, subscription.KindNotifyUpload, orgID).ID, "run_after = now() - interval '31 minutes'")
	setJob(t, owner, enqueueJobOf(t, owner, subscription.KindNotifyUpload, uuid.NewV7().String()).ID, "run_after = now() - interval '31 minutes', claimed_until = now() - interval '31 minutes'")
	setJob(t, owner, enqueueJobOf(t, owner, subscription.KindNotifyUpload, orgID).ID, "run_after = now() + interval '1 hour', last_error = 'subscriber down'")
	setJob(t, owner, enqueueJobOf(t, owner, model.KindPurgeFiles, orgID).ID, "run_after = now() + interval '1 hour', last_error = 'storage down'")
	enqueueJobOf(t, owner, model.KindPurgeFiles, orgID)
	repo := owner.Models(noop.NewLoggerProvider(), organization.MinPendingNotifications)
	m, err := repo.CreateModel(ctx, orgID, "detector", "detector", onnxBuild, nil, model.Idempotency{})
	if err != nil {
		t.Fatal(err)
	}
	pendingBuild(t, repo, orgID, m.ID, time.Now().Add(-31*time.Minute))
	pendingBuild(t, repo, orgID, m.ID, time.Now().Add(-time.Minute))
	kept := keepNotifications(t, owner, orgID, 2)
	for id, age := range map[string]string{kept[0].ID: "31 days", kept[1].ID: "30 days 10 minutes"} {
		if _, err := owner.pool.Exec(ctx, "UPDATE notifications SET created_at = now() - $2::interval WHERE id = $1", id, age); err != nil {
			t.Fatal(err)
		}
	}

	lateness, err := open(t, url, AdminRole).Install().Lateness(ctx, time.Now().Add(-install.LateAfter))

	if want := (install.Lateness{Jobs: 1, FailingPurges: 1, Uploads: 1, Notifications: 1}); err != nil || lateness != want {
		t.Fatalf("lateness = %+v (%v), want %+v", lateness, err, want)
	}
}

func TestTheAdminRoleReadsTheLatestMigrationAsTheSchemaVersion(t *testing.T) {
	db, url := migratedDatabase(t)
	if _, err := db.Up(context.Background(), recordGrants); err != nil {
		t.Fatal(err)
	}
	steps, err := migrationSteps()
	if err != nil {
		t.Fatal(err)
	}

	version, err := open(t, url, AdminRole).Install().SchemaVersion(context.Background())

	if want := versionOf(steps[len(steps)-1].base); err != nil || version != want {
		t.Fatalf("schema version = %q (%v), want %q", version, err, want)
	}
}
