package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/organization"
)

func TestIdsThatCouldReachAnotherRouteAreRefusedBeforeSending(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("request %s %s sent, want none", r.Method, r.URL.Path)
	}))
	t.Cleanup(server.Close)
	client := &Client{rest.Client{URL: server.URL, HTTP: server.Client()}}
	calls := []struct {
		name string
		call func(ctx context.Context, id string) error
	}{
		{"set limits", func(ctx context.Context, id string) error {
			_, err := client.SetLimits(ctx, id, organization.Patch{SetsMaxFileSize: true})
			return err
		}},
		{"set the location", func(ctx context.Context, id string) error {
			_, err := client.SetOrganizationLocation(ctx, id, "acme-eu")
			return err
		}},
		{"usage", func(ctx context.Context, id string) error { _, err := client.Usage(ctx, id, ""); return err }},
		{"list service accounts", func(ctx context.Context, id string) error { _, err := client.ServiceAccounts(ctx, id); return err }},
		{"create service account", func(ctx context.Context, id string) error {
			_, err := client.CreateServiceAccount(ctx, id, "pipeline")
			return err
		}},
		{"withdraw from organization", func(ctx context.Context, id string) error {
			return client.WithdrawServiceAccount(ctx, id, "0190a7f4-0000-7000-8000-000000000000")
		}},
		{"withdraw service account", func(ctx context.Context, id string) error {
			return client.WithdrawServiceAccount(ctx, "0190a7f4-0000-7000-8000-000000000000", id)
		}},
		{"rotate from organization", func(ctx context.Context, id string) error {
			_, err := client.RotateServiceAccountKey(ctx, id, "0190a7f4-0000-7000-8000-000000000000", time.Hour)
			return err
		}},
		{"revoke operator", func(ctx context.Context, name string) error { return client.RevokeOperator(ctx, name) }},
		{"replace a location's credentials", func(ctx context.Context, name string) error {
			_, err := client.SetStorageLocationCredentials(ctx, name, location.CredentialPairs{})
			return err
		}},
		{"delete a location", func(ctx context.Context, name string) error { return client.DeleteStorageLocation(ctx, name) }},
		{"rotate service account", func(ctx context.Context, id string) error {
			_, err := client.RotateServiceAccountKey(ctx, "0190a7f4-0000-7000-8000-000000000000", id, time.Hour)
			return err
		}},
	}
	var sent []string
	for _, call := range calls {
		for _, id := range []string{"", ".", ".."} {
			if err := call.call(t.Context(), id); err == nil || !strings.Contains(err.Error(), "invalid id") {
				sent = append(sent, fmt.Sprintf("%s %q: %v", call.name, id, err))
			}
		}
	}
	if len(sent) > 0 {
		t.Fatalf("ids not refused as invalid: %v", sent)
	}
}
