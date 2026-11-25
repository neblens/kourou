package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/neblens/kourou/domain/organisation"
	"github.com/neblens/kourou/domain/serviceaccount"
)

func (a routes) createOrganisation(w http.ResponseWriter, r *http.Request) error {
	name, err := decodeName(w, r)
	if err != nil {
		return err
	}
	o, err := a.Organisations.Create(r.Context(), name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, a.withCap(o))
	return nil
}

func (a routes) listOrganisations(w http.ResponseWriter, r *http.Request) error {
	organisations, err := a.Organisations.List(r.Context())
	if err != nil {
		return err
	}
	for i, o := range organisations {
		organisations[i] = a.withCap(o)
	}
	writeJSON(w, http.StatusOK, organisations)
	return nil
}

func (a routes) registerServiceAccount(w http.ResponseWriter, r *http.Request) error {
	name, err := decodeName(w, r)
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
	writeJSON(w, http.StatusCreated, struct {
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
	writeJSON(w, http.StatusOK, serviceAccounts)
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
	if err := decodeJSON(w, r, &req); err != nil {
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
	writeJSON(w, http.StatusOK, a.withCap(o))
	return nil
}

func patchCap(patch json.RawMessage, current *int64) (*int64, error) {
	if patch == nil {
		return current, nil
	}
	var size *int64
	if err := json.Unmarshal(patch, &size); err != nil {
		return nil, fmt.Errorf("%w: max_archive_size must be a number of bytes or null", errInvalidRequest)
	}
	if size == nil {
		return nil, nil
	}
	if err := organisation.ValidCap(*size); err != nil {
		return nil, fmt.Errorf("max_archive_size: %w", err)
	}
	return size, nil
}

func (a routes) withCap(o organisation.Organisation) organisation.Organisation {
	o.MaxArchiveSize = cmp.Or(o.MaxArchiveSize, &a.maxArchiveSize)
	return o
}
