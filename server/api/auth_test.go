package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func getModels(t *testing.T, server *httptest.Server, authorization string) response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, server.URL+"/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", authorization)
	return send(t, req)
}

func TestClientRoutesRefuseMissingWrongAndLinkKeys(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name          string
		authorization string
	}{
		{"no key", ""},
		{"wrong key", "Bearer kou_" + strings.Repeat("0", 64)},
		{"link key", "Bearer " + testLinkKey},
		{"key without the Bearer scheme", org.key},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := getModels(t, server, tt.authorization)

			if res.status != http.StatusUnauthorized || len(res.body) != 0 {
				t.Fatalf("answer = %d %q, want 401 with an empty body", res.status, res.body)
			}
		})
	}
}

func TestBearerSchemeIsCaseInsensitive(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)

	res := getModels(t, server, "bearer "+org.key)

	wantStatus(t, res, http.StatusOK)
}

func TestWithdrawnServiceAccountIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	if err := serviceaccount.Withdraw(context.Background(), testOwner.ServiceAccounts(), org.id, org.serviceAccountID); err != nil {
		t.Fatal(err)
	}

	res := call(t, http.MethodGet, server.URL+"/models", org.key, nil)

	if res.status != http.StatusUnauthorized || len(res.body) != 0 {
		t.Fatalf("answer = %d %q, want 401 with an empty body", res.status, res.body)
	}
}

func TestAdminRoutesAreNotServedByTheAPI(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)

	res := call(t, http.MethodGet, server.URL+"/admin/organisations", org.key, nil)

	wantStatus(t, res, http.StatusNotFound)
}

func TestOrganisationCapReplacesTheInstallDefault(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name       string
		cap        int64
		size       int64
		wantStatus int
	}{
		{"raised cap accepts a file over the default", 64 * mib, testMaxFileSize + 1, http.StatusCreated},
		{"lowered cap refuses a file over it", 16 * mib, 16*mib + 1, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			tg := newTarget(t, server, org)
			if _, err := testOwner.Organisations().Update(context.Background(), org.id, organisation.Patch{SetsMaxFileSize: true, MaxFileSize: &tt.cap}); err != nil {
				t.Fatal(err)
			}
			req := tg.request(newArchive())
			req["size"] = tt.size

			res := call(t, http.MethodPost, tg.collection, org.key, req)

			wantStatus(t, res, tt.wantStatus)
		})
	}
}

func TestEveryCreatedIDIsAUUIDv7(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")

	ids := map[string]string{"organisation": org.id, "service account": org.serviceAccountID, "model": modelID, "version": createVersion(t, server, org.key, modelID, "v1").ID}

	var notV7 []string
	for kind, id := range ids {
		if u, err := uuid.Parse(id); err != nil || u[6]>>4 != 7 {
			notV7 = append(notV7, kind+" "+id)
		}
	}
	if len(notV7) > 0 {
		t.Fatalf("IDs not UUID v7: %v", notV7)
	}
}
