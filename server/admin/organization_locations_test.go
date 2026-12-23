package admin

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/organization"
)

const invalidLocation = "invalid request: storage_location must be the name of a storage location, or default"

func declareLocation(t *testing.T, a testAdmin) string {
	t.Helper()
	name := newLocationName()
	wantStatus(t, a.call(t, http.MethodPost, locationsPath, declaration(name)), http.StatusCreated)
	return name
}

func organizationOf(t *testing.T, a testAdmin, id string) organization.Organization {
	t.Helper()
	res := a.call(t, http.MethodGet, "/admin/organizations/"+id, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[organization.Organization](t, res)
}

func reasonOf(t *testing.T, res response) string {
	t.Helper()
	return decode[struct{ Error string }](t, res).Error
}

func TestAnOrganizationIsCreatedInItsLocationAndDetachedFromIt(t *testing.T) {
	a := newAdmin(t)
	name := declareLocation(t, a)

	res := a.call(t, http.MethodPost, "/admin/organizations", map[string]string{"name": "acme", "storage_location": name})

	wantStatus(t, res, http.StatusCreated)
	created := decode[organization.Organization](t, res)
	want := organization.Organization{ID: created.ID, Name: "acme", CreatedAt: created.CreatedAt, StorageLimit: -1, DownloadLimit: -1, RateLimits: map[string]organization.Rate{}, NotificationRetries: 14, StorageLocation: name}
	wantEqual(t, []organization.Organization{created, organizationOf(t, a, created.ID)}, []organization.Organization{want, want})
	wantListed(t, a, want)
	detached := a.call(t, http.MethodPatch, "/admin/organizations/"+created.ID, map[string]string{"storage_location": "default"})
	wantStatus(t, detached, http.StatusOK)
	want.StorageLocation = "default"
	wantEqual(t, decode[organization.Organization](t, detached), want)
	wantStatus(t, a.call(t, http.MethodDelete, locationsPath+"/"+name, nil), http.StatusNoContent)
}

func TestAnOrganizationWithoutABuildChangesLocation(t *testing.T) {
	a := newAdmin(t)
	name := declareLocation(t, a)
	tests := []struct {
		name  string
		given func(orgID string) error
	}{
		{"nothing uploaded", func(string) error { return nil }},
		{"an upload canceled", func(orgID string) error {
			return testModels.CancelUpload(context.Background(), declareUpload(t, orgID, 1))
		}},
		{"a deleted build whose file awaits its removal", func(orgID string) error {
			f := declareUpload(t, orgID, 1)
			if _, err := testModels.StoreBuild(context.Background(), f, 1, uuid.NewV7().String()); err != nil {
				return err
			}
			return testModels.DeleteBuild(context.Background(), orgID, f)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := a.newTenant(t)
			if err := tt.given(org.id); err != nil {
				t.Fatal(err)
			}

			res := a.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]string{"storage_location": name})

			wantStatus(t, res, http.StatusOK)
			if got := decode[organization.Organization](t, res).StorageLocation; got != name {
				t.Fatalf("location = %q, want %q", got, name)
			}
		})
	}
}

func TestAnOrganizationWithBuildsKeepsItsLocationAndEveryLimitSentWithTheChange(t *testing.T) {
	a := newAdmin(t)
	name := declareLocation(t, a)
	tests := []struct {
		name               string
		stored, unfinished int
		reason             string
	}{
		{"stored builds", 2, 0, "the organization has 2 builds and 0 uploads in progress: its storage location can no longer change"},
		{"an unfinished upload", 0, 1, "the organization has 0 builds and 1 upload in progress: its storage location can no longer change"},
		{"both", 1, 2, "the organization has 1 build and 2 uploads in progress: its storage location can no longer change"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := a.newTenant(t)
			for i := range tt.stored + tt.unfinished {
				f := declareUpload(t, org.id, 1)
				if i >= tt.stored {
					continue
				}
				if _, err := testModels.StoreBuild(context.Background(), f, 1, uuid.NewV7().String()); err != nil {
					t.Fatal(err)
				}
			}
			before := organizationOf(t, a, org.id)

			res := a.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]any{"storage_location": name, "storage_limit": 5})

			wantStatus(t, res, http.StatusConflict)
			if got := reasonOf(t, res); got != tt.reason {
				t.Fatalf("reason = %q, want %q", got, tt.reason)
			}
			wantEqual(t, organizationOf(t, a, org.id), before)
			same := a.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]any{"storage_location": "default", "storage_limit": 5})
			wantStatus(t, same, http.StatusOK)
		})
	}
}

func TestAnUnusableLocationIsRefusedAndChangesOrCreatesNothing(t *testing.T) {
	a := newAdmin(t)
	org := a.newTenant(t)
	before := organizationOf(t, a, org.id)
	const unknown = "storage location not found"
	tests := []struct {
		name     string
		location any
		status   int
		reason   string
	}{
		{"unknown", newLocationName(), http.StatusNotFound, unknown},
		{"never a valid name", "acme\x00", http.StatusNotFound, unknown},
		{"empty", "", http.StatusBadRequest, invalidLocation},
		{"null", nil, http.StatusBadRequest, invalidLocation},
		{"not a string", 1, http.StatusBadRequest, invalidLocation},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := newOrgName()

			created := a.call(t, http.MethodPost, "/admin/organizations", map[string]any{"name": name, "storage_location": tt.location})
			patched := a.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]any{"storage_location": tt.location, "storage_limit": 5})

			for request, res := range map[string]response{"creation": created, "change": patched} {
				if res.status != tt.status || reasonOf(t, res) != tt.reason {
					t.Errorf("%s = %d %s, want %d %s", request, res.status, res.body, tt.status, tt.reason)
				}
			}
			wantEqual(t, organizationOf(t, a, org.id), before)
			for _, o := range listAll[organization.Organization](t, a, "/admin/organizations") {
				if o.Name == name {
					t.Fatalf("organization %+v was created, want none", o)
				}
			}
		})
	}
}

func TestAnUnusableLocationIsReportedForTheInstallAndNotInItsInstances(t *testing.T) {
	const reason = "the services API cannot use storage location 0197, see its log"
	me := install.Instance{Process: "api", Instance: uuid.NewV7().String(), Config: map[string]string{}, Locations: &install.Check{Reason: reason}}
	if err := testRecorder.Record(context.Background(), me); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testRecorder.Forget(context.Background(), me) })

	res := newAdmin(t).call(t, http.MethodGet, diagnosticPath, nil)

	wantStatus(t, res, http.StatusOK)
	got := decode[struct {
		StorageLocations install.Check    `json:"storage_locations"`
		Instances        []map[string]any `json:"instances"`
	}](t, res)
	wantEqual(t, got.StorageLocations, install.Check{Reason: reason})
	for _, i := range got.Instances {
		if _, ok := i["locations"]; ok {
			t.Fatalf("instance = %v, want no location verdict", i)
		}
	}
}

func TestOperatorCreatesAnOrganizationInALocationThenMovesIt(t *testing.T) {
	op, a := newOperator(t), newAdmin(t)
	first, second, name := declareLocation(t, a), declareLocation(t, a), newOrgName()

	org := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name, "--location", first))
	id, created := serverFields(t, org)
	want := orgJSON(id, name, created, -1)
	want["storage_location"] = first
	wantEqual(t, org, want)
	moved := table(op.succeed(t, "organizations", "set-location", id, second).stdout)
	listed := table(op.succeed(t, "organizations", "list").stdout)

	row := []string{id, name, tableTime(t, created), "default", "unlimited", "unlimited", "0", "B", "14", "default", "default", second}
	wantEqual(t, moved, [][]string{organizationsHeader, row})
	wantRow(t, listed, organizationsHeader, row)
	refused := runCLI(t, op.home, "organizations", "set-location", id, "undeclared")
	if refused.err == nil || !strings.Contains(refused.err.Error(), "storage location not found") {
		t.Fatalf("moving to an undeclared location = %v, want it refused as not found", refused.err)
	}
}
