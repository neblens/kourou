package admin

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type routes struct {
	Config
	maxArchiveSize int64
}

func newHandler(cfg Config, maxArchiveSize int64) http.Handler {
	rt := routes{cfg, maxArchiveSize}
	mux := http.NewServeMux()
	mux.Handle("POST /admin/organisations", requireCert(rt.createOrganisation))
	mux.Handle("GET /admin/organisations", requireCert(rt.listOrganisations))
	mux.Handle("PATCH /admin/organisations/{org_id}", requireCert(rt.setCap))
	mux.Handle("POST /admin/organisations/{org_id}/service-accounts", requireCert(rt.registerServiceAccount))
	mux.Handle("GET /admin/organisations/{org_id}/service-accounts", requireCert(rt.listServiceAccounts))
	mux.Handle("DELETE /admin/organisations/{org_id}/service-accounts/{service_account_id}", requireCert(rt.withdrawServiceAccount))
	return mux
}

func requireCert(next func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := next(w, r); err != nil {
			web.Fail(w, r, err)
		}
	})
}

func (a routes) createOrganisation(w http.ResponseWriter, r *http.Request) error {
	name, err := web.DecodeName(w, r)
	if err != nil {
		return err
	}
	o, err := a.Organisations.Create(r.Context(), name)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusCreated, o.WithDefaultCap(a.maxArchiveSize))
	return nil
}

func (a routes) listOrganisations(w http.ResponseWriter, r *http.Request) error {
	organisations, err := a.Organisations.List(r.Context())
	if err != nil {
		return err
	}
	for i, o := range organisations {
		organisations[i] = o.WithDefaultCap(a.maxArchiveSize)
	}
	web.WriteJSON(w, http.StatusOK, organisations)
	return nil
}

func (a routes) registerServiceAccount(w http.ResponseWriter, r *http.Request) error {
	name, err := web.DecodeName(w, r)
	if err != nil {
		return err
	}
	o, err := organisation.Find(r.Context(), a.Organisations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	s, key, err := serviceaccount.Register(r.Context(), a.ServiceAccounts, o.ID, name)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusCreated, struct {
		serviceaccount.ServiceAccount
		Key string `json:"key"`
	}{s, key})
	return nil
}

func (a routes) listServiceAccounts(w http.ResponseWriter, r *http.Request) error {
	o, err := organisation.Find(r.Context(), a.Organisations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	serviceAccounts, err := a.ServiceAccounts.List(r.Context(), o.ID)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, serviceAccounts)
	return nil
}

func (a routes) withdrawServiceAccount(w http.ResponseWriter, r *http.Request) error {
	o, err := organisation.Find(r.Context(), a.Organisations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	if err := serviceaccount.Withdraw(r.Context(), a.ServiceAccounts, o.ID, r.PathValue("service_account_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type capRequest struct {
	MaxArchiveSize json.RawMessage `json:"max_archive_size"`
}

func (a routes) setCap(w http.ResponseWriter, r *http.Request) error {
	var req capRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	o, err := organisation.Find(r.Context(), a.Organisations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	if o.MaxArchiveSize, err = patchCap(req.MaxArchiveSize, o.MaxArchiveSize); err != nil {
		return err
	}
	o, err = a.Organisations.SetCap(r.Context(), o.ID, o.MaxArchiveSize)
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, o.WithDefaultCap(a.maxArchiveSize))
	return nil
}

func patchCap(patch json.RawMessage, current *int64) (*int64, error) {
	if patch == nil {
		return current, nil
	}
	var size *int64
	if err := json.Unmarshal(patch, &size); err != nil {
		return nil, fmt.Errorf("%w: max_archive_size must be a number of bytes or null", web.ErrInvalidRequest)
	}
	if size == nil {
		return nil, nil
	}
	if err := organisation.ValidCap(*size); err != nil {
		return nil, fmt.Errorf("max_archive_size: %w", err)
	}
	return size, nil
}
