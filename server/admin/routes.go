package admin

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type routes struct {
	Config
	limits    limits
	clientCAs *x509.CertPool
}

func newHandler(cfg Config, limits limits, clientCAs *x509.CertPool) http.Handler {
	rt := routes{cfg, limits, clientCAs}
	mux := http.NewServeMux()
	mux.Handle("POST /admin/organizations", rt.requireCert(rt.limits.write, rt.createOrganization))
	mux.Handle("GET /admin/organizations", rt.requireCert(rt.limits.read, rt.listOrganizations))
	mux.Handle("GET /admin/organizations/{org_id}", rt.requireCert(rt.limits.read, rt.getOrganization))
	mux.Handle("PATCH /admin/organizations/{org_id}", rt.requireCert(rt.limits.write, rt.patchOrganization))
	mux.Handle("GET /admin/usage", rt.requireCert(rt.limits.read, rt.usage))
	mux.Handle("GET /admin/organizations/{org_id}/usage", rt.requireCert(rt.limits.read, rt.usage))
	mux.Handle("POST /admin/organizations/{org_id}/service-accounts", rt.requireCert(rt.limits.write, rt.registerServiceAccount))
	mux.Handle("GET /admin/organizations/{org_id}/service-accounts", rt.requireCert(rt.limits.read, rt.listServiceAccounts))
	mux.Handle("DELETE /admin/organizations/{org_id}/service-accounts/{service_account_id}", rt.requireCert(rt.limits.write, rt.withdrawServiceAccount))
	mux.Handle("POST /admin/organizations/{org_id}/service-accounts/{service_account_id}/key", rt.requireCert(rt.limits.write, rt.rotateServiceAccountKey))
	mux.Handle("POST /admin/operators", rt.requireCert(rt.limits.write, rt.registerOperator))
	mux.Handle("GET /admin/operators", rt.requireCert(rt.limits.read, rt.listOperators))
	mux.Handle("DELETE /admin/operators/{name}", rt.requireCert(rt.limits.write, rt.revokeOperator))
	mux.Handle("PUT /admin/operators/{name}/certificate", rt.requireCert(rt.limits.write, rt.renewOperator))
	mux.Handle("POST /admin/storage-locations", rt.requireCert(rt.limits.write, rt.createLocation))
	mux.Handle("GET /admin/storage-locations", rt.requireCert(rt.limits.read, rt.listLocations))
	mux.Handle("PATCH /admin/storage-locations/{name}", rt.requireCert(rt.limits.write, rt.patchLocation))
	mux.Handle("DELETE /admin/storage-locations/{name}", rt.requireCert(rt.limits.write, rt.deleteLocation))
	mux.Handle("GET /admin/install/diagnostic", withDeadline(diagnosticTimeout, rt.requireCert(rt.limits.read, rt.diagnose)))
	return web.Observe(web.Telemetry{Logs: cfg.Logs, Traces: cfg.Traces}, mux)
}

func (a routes) requireCert(tier web.Tier, next func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		client := r.TLS.PeerCertificates[0]
		web.Identify(r.Context(), web.Caller{ClientCert: client.Subject.String()})
		fingerprint := operator.Fingerprint(client.Raw)
		if a.limits.certificates.Refuse(w, r, web.Budget{Tier: tier, ID: fingerprint}) {
			return
		}
		active, err := a.Operators.Active(r.Context(), fingerprint)
		if err != nil {
			web.Fail(w, r, err)
			return
		}
		if !active {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := next(w, r); err != nil {
			web.Fail(w, r, err)
		}
	})
}

func (a routes) createOrganization(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Name            string          `json:"name"`
		StorageLocation json.RawMessage `json:"storage_location"`
	}
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := web.ValidName(req.Name); err != nil {
		return err
	}
	at, err := parseStorageLocation(req.StorageLocation)
	if err != nil {
		return err
	}
	if at == nil {
		at = new(model.DefaultLocation)
	}
	o, err := a.Organizations.Create(r.Context(), req.Name, *at)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, o)
	return nil
}

func parseStorageLocation(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	var name *string
	if err := json.Unmarshal(raw, &name); err != nil || name == nil || *name == "" {
		return nil, fmt.Errorf("%w: storage_location must be the name of a storage location, or %s", web.ErrInvalidRequest, model.DefaultLocation)
	}
	if !location.ValidName(*name) {
		return nil, location.ErrNotFound
	}
	return name, nil
}

func (a routes) listOrganizations(w http.ResponseWriter, r *http.Request) error {
	return web.WritePage(w, r, organization.ValidID, func(o organization.Organization) string { return o.ID }, func(after string, limit int) ([]organization.Organization, error) {
		return a.Organizations.List(r.Context(), after, limit)
	})
}

func (a routes) registerServiceAccount(w http.ResponseWriter, r *http.Request) error {
	name, err := web.DecodeName(w, r)
	if err != nil {
		return err
	}
	o, err := organization.Find(r.Context(), a.Organizations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	s, key, err := serviceaccount.Register(r.Context(), a.ServiceAccounts, o.ID, name)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, serviceaccount.Registered{ServiceAccount: s, Key: key})
	return nil
}

func (a routes) listServiceAccounts(w http.ResponseWriter, r *http.Request) error {
	return web.WritePage(w, r, serviceaccount.ValidID, func(s serviceaccount.ServiceAccount) string { return s.ID }, func(after string, limit int) ([]serviceaccount.ServiceAccount, error) {
		o, err := organization.Find(r.Context(), a.Organizations, r.PathValue("org_id"))
		if err != nil {
			return nil, err
		}
		return a.ServiceAccounts.List(r.Context(), o.ID, after, limit)
	})
}

func (a routes) withdrawServiceAccount(w http.ResponseWriter, r *http.Request) error {
	o, err := organization.Find(r.Context(), a.Organizations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	if err := serviceaccount.Withdraw(r.Context(), a.ServiceAccounts, o.ID, r.PathValue("service_account_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type rotateRequest struct {
	Grace int64 `json:"grace"`
}

func (a routes) rotateServiceAccountKey(w http.ResponseWriter, r *http.Request) error {
	req := rotateRequest{Grace: serviceaccount.DefaultGrace}
	if err := web.DecodeJSON(w, r, &req); err != nil && !errors.Is(err, web.ErrEmptyBody) {
		return err
	}
	if err := serviceaccount.CheckRotation(r.PathValue("service_account_id"), req.Grace); err != nil {
		return err
	}
	o, err := organization.Find(r.Context(), a.Organizations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	s, key, err := serviceaccount.Rotate(r.Context(), a.ServiceAccounts, o.ID, r.PathValue("service_account_id"), req.Grace)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, serviceaccount.Registered{ServiceAccount: s, Key: key})
	return nil
}

type organizationPatch struct {
	MaxFileSize             json.RawMessage   `json:"max_file_size"`
	StorageLimit            json.RawMessage   `json:"storage_limit"`
	DownloadLimit           json.RawMessage   `json:"download_limit"`
	RateLimits              map[string]string `json:"rate_limits"`
	MaxPendingNotifications json.RawMessage   `json:"max_pending_notifications"`
	MaxReplayNotifications  json.RawMessage   `json:"max_replay_notifications"`
	StorageLocation         json.RawMessage   `json:"storage_location"`
}

func (a routes) getOrganization(w http.ResponseWriter, r *http.Request) error {
	o, err := organization.Find(r.Context(), a.Organizations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, o)
	return nil
}

func (a routes) patchOrganization(w http.ResponseWriter, r *http.Request) error {
	var req organizationPatch
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	p := organization.Patch{SetsMaxFileSize: req.MaxFileSize != nil, SetsMaxPendingNotifications: req.MaxPendingNotifications != nil, SetsMaxReplayNotifications: req.MaxReplayNotifications != nil}
	var err error
	if p.SetsMaxFileSize {
		if p.MaxFileSize, err = parseNullable("max_file_size", "a number of bytes or null", req.MaxFileSize, organization.ValidCap); err != nil {
			return err
		}
	}
	if p.StorageLimit, err = web.ParseLimit("storage_limit", req.StorageLimit); err != nil {
		return err
	}
	if p.DownloadLimit, err = web.ParseLimit("download_limit", req.DownloadLimit); err != nil {
		return err
	}
	if p.RateLimits, err = parseRateLimits(req.RateLimits); err != nil {
		return err
	}
	if p.SetsMaxPendingNotifications {
		if p.MaxPendingNotifications, err = parseNullable("max_pending_notifications", fmt.Sprintf("a whole number of at least %d", organization.MinPendingNotifications), req.MaxPendingNotifications, organization.ValidPendingNotifications); err != nil {
			return err
		}
	}
	if p.SetsMaxReplayNotifications {
		if p.MaxReplayNotifications, err = parseNullable("max_replay_notifications", "a whole number of at least 1", req.MaxReplayNotifications, organization.ValidReplayNotifications); err != nil {
			return err
		}
	}
	if p.StorageLocation, err = parseStorageLocation(req.StorageLocation); err != nil {
		return err
	}
	o, err := organization.Update(r.Context(), a.Organizations, r.PathValue("org_id"), p)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, o)
	return nil
}

func parseNullable[T int | int64](field, want string, patch json.RawMessage, valid func(T) error) (*T, error) {
	var v *T
	if err := json.Unmarshal(patch, &v); err != nil {
		return nil, fmt.Errorf("%w: %s must be %s", web.ErrInvalidRequest, field, want)
	}
	if v == nil {
		return nil, nil
	}
	if err := valid(*v); err != nil {
		return nil, fmt.Errorf("%s: %w", field, err)
	}
	return v, nil
}

func parseRateLimits(patch map[string]string) (map[string]*organization.Rate, error) {
	limits := map[string]*organization.Rate{}
	for _, family := range slices.Sorted(maps.Keys(patch)) {
		if !slices.Contains(organization.RateFamilies, family) {
			return nil, fmt.Errorf("%w: rate_limits.%s: want one of %s", web.ErrInvalidRequest, family, strings.Join(organization.RateFamilies, ", "))
		}
		rate, err := organization.ParseRateOrOff(patch[family])
		if err != nil {
			return nil, fmt.Errorf("%w: rate_limits.%s must be a rate such as 100/m, or off", web.ErrInvalidRequest, family)
		}
		limits[family] = rate
	}
	return limits, nil
}
