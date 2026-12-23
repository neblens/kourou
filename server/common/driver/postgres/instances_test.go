package postgres

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/install"
)

func record(t *testing.T, db *DB, process, instance string) {
	t.Helper()
	me := install.Instance{Process: process, Instance: instance, Version: "1.4.0", Config: map[string]string{"API_PORT": "3100"}}
	if err := db.Recorder().Record(context.Background(), me); err != nil {
		t.Fatal(err)
	}
}

func lastSeen(t *testing.T, owner *DB, instance, ago string) {
	t.Helper()
	if _, err := owner.pool.Exec(context.Background(), "UPDATE admin.install_instances SET seen_at = now() - $2::interval WHERE instance = $1", instance, ago); err != nil {
		t.Fatal(err)
	}
}

func instanceNames(instances []install.Instance) []string {
	var names []string
	for _, i := range instances {
		names = append(names, i.Process+"/"+i.Instance)
	}
	return names
}

func TestAnInstanceRecordingAgainKeepsOneRowItsStartKeptAndItsLastSeenMoved(t *testing.T) {
	owner, url := migratedDatabase(t)
	api, admin := open(t, url, APIRole), open(t, url, AdminRole).Install()
	record(t, api, "api", "api-1")
	lastSeen(t, owner, "api-1", "5 minutes")
	before, err := admin.Instances(context.Background(), time.Now().Add(-install.LateAfter))
	if err != nil || len(before) != 1 {
		t.Fatalf("instances = %+v (%v), want one", before, err)
	}

	record(t, api, "api", "api-1")

	after, err := admin.Instances(context.Background(), time.Now().Add(-install.LateAfter))
	if err != nil || len(after) != 1 {
		t.Fatalf("instances = %+v (%v), want one", after, err)
	}
	want := install.Instance{Process: "api", Instance: "api-1", Version: "1.4.0", StartedAt: before[0].StartedAt, SeenAt: after[0].SeenAt, Config: map[string]string{"API_PORT": "3100"}}
	if !reflect.DeepEqual(after[0], want) || !after[0].SeenAt.After(before[0].SeenAt) {
		t.Fatalf("instance = %+v, want %+v seen after %v", after[0], want, before[0].SeenAt)
	}
}

func TestAnInstanceIsListedWithTheVerdictOfItsLastMasterKeyCheck(t *testing.T) {
	ctx := context.Background()
	_, url := migratedDatabase(t)
	admin := open(t, url, AdminRole).Install()
	for process, role := range map[string]string{"api": APIRole, "devices": DevicesRole} {
		t.Run(process, func(t *testing.T) {
			recorder := open(t, url, role).Recorder()
			for _, verdict := range []*install.Check{{Reason: "old token"}, {Healthy: true}, nil} {
				if err := recorder.Record(ctx, install.Instance{Process: process, Instance: process, Config: map[string]string{}, MasterKey: verdict}); err != nil {
					t.Fatal(err)
				}

				instances, err := admin.Instances(ctx, time.Time{})

				i := slices.IndexFunc(instances, func(i install.Instance) bool { return i.Process == process })
				if err != nil || i < 0 || !reflect.DeepEqual(instances[i].MasterKey, verdict) {
					t.Fatalf("instances = %+v (%v), want %s with the verdict %+v", instances, err, process, verdict)
				}
			}
		})
	}
}

func TestAServicesAPIInstanceIsListedWithTheVerdictOfItsLastLocationCheck(t *testing.T) {
	ctx := context.Background()
	_, url := migratedDatabase(t)
	recorder, admin := open(t, url, APIRole).Recorder(), open(t, url, AdminRole).Install()
	for _, verdict := range []*install.Check{{Reason: "unreachable"}, {Healthy: true}, nil} {
		if err := recorder.Record(ctx, install.Instance{Process: "api", Instance: "api", Config: map[string]string{}, Locations: verdict}); err != nil {
			t.Fatal(err)
		}

		instances, err := admin.Instances(ctx, time.Time{})

		if err != nil || len(instances) != 1 || !reflect.DeepEqual(instances[0].Locations, verdict) {
			t.Fatalf("instances = %+v (%v), want one with the verdict %+v", instances, err, verdict)
		}
	}
}

func TestAnInstanceOfThePreviousReleaseStillRecordsItselfAcrossTheLocationMigration(t *testing.T) {
	ctx := context.Background()
	_, url := migratedDatabase(t)

	_, err := open(t, url, APIRole).pool.Exec(ctx, "SELECT admin.record_api_instance($1, $2, $3, $4)", "previous", "1.4.0", map[string]string{}, &install.Check{Healthy: true})

	if err != nil {
		t.Fatalf("record = %v, want none", err)
	}
}

func TestAnInstanceOfThePreviousReleaseStillRecordsItselfAcrossTheMasterKeyMigration(t *testing.T) {
	ctx := context.Background()
	owner, url := migratedDatabase(t)
	previous := map[string]*DB{
		"SELECT admin.record_api_instance($1, $2, $3)":     open(t, url, APIRole),
		"SELECT admin.record_devices_instance($1, $2, $3)": open(t, url, DevicesRole),
	}
	recordAll := func() {
		t.Helper()
		for query, db := range previous {
			if _, err := db.pool.Exec(ctx, query, "previous", "1.4.0", map[string]string{}); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
	}
	revertAfter(t, owner, "20270104120000")
	recordAll()
	if _, err := owner.Up(ctx, SkipTestGrants); err != nil {
		t.Fatal(err)
	}

	recordAll()

	instances, err := open(t, url, AdminRole).Install().Instances(ctx, time.Time{})
	if want := []string{"api/previous", "devices/previous"}; err != nil || !slices.Equal(instanceNames(instances), want) || install.MasterKeyOf(instances) != nil {
		t.Fatalf("instances = %+v (%v), want %q without a verdict", instances, err, want)
	}
}

func TestOnlyInstancesSeenWithinHalfAnHourAreListed(t *testing.T) {
	owner, url := migratedDatabase(t)
	api := open(t, url, APIRole)
	record(t, api, "api", "fresh")
	record(t, api, "api", "stale")
	lastSeen(t, owner, "fresh", "29 minutes")
	lastSeen(t, owner, "stale", "31 minutes")

	instances, err := open(t, url, AdminRole).Install().Instances(context.Background(), time.Now().Add(-install.LateAfter))

	if want := []string{"api/fresh"}; err != nil || !slices.Equal(instanceNames(instances), want) {
		t.Fatalf("instances = %q (%v), want %q", instanceNames(instances), err, want)
	}
}

func TestAForgottenInstanceIsGoneAndTheAdminRecordPurgesEveryProcessUnseenForADay(t *testing.T) {
	owner, url := migratedDatabase(t)
	api, devices, admin := open(t, url, APIRole), open(t, url, DevicesRole), open(t, url, AdminRole)
	record(t, api, "api", "forgotten")
	if err := api.Recorder().Forget(context.Background(), install.Instance{Process: "api", Instance: "forgotten"}); err != nil {
		t.Fatal(err)
	}
	record(t, api, "api", "old-api")
	record(t, devices, "devices", "old-devices")
	record(t, admin, "admin", "old-admin")
	record(t, api, "api", "recent")
	for instance, ago := range map[string]string{"old-api": "25 hours", "old-devices": "25 hours", "old-admin": "25 hours", "recent": "23 hours"} {
		lastSeen(t, owner, instance, ago)
	}

	record(t, admin, "admin", "admin-1")

	instances, err := admin.Install().Instances(context.Background(), time.Time{})
	if want := []string{"admin/admin-1", "api/recent"}; err != nil || !slices.Equal(instanceNames(instances), want) {
		t.Fatalf("instances = %q (%v), want %q", instanceNames(instances), err, want)
	}
}
