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
	writeJSON(w, http.StatusCreated, a.withCaps(o))
	return nil
}

func (a routes) listOrganisations(w http.ResponseWriter, r *http.Request) error {
	organisations, err := a.Organisations.List(r.Context())
	if err != nil {
		return err
	}
	for i, o := range organisations {
		organisations[i] = a.withCaps(o)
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

type capsRequest struct {
	MaxConfigSize  json.RawMessage `json:"max_config_size"`
	MaxWeightsSize json.RawMessage `json:"max_weights_size"`
}

func (a routes) setCaps(w http.ResponseWriter, r *http.Request) error {
	var req capsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	o, err := organisation.Find(r.Context(), a.Organisations, r.PathValue("org_id"))
	if err != nil {
		return err
	}
	if o.MaxConfigSize, err = patchCap("max_config_size", req.MaxConfigSize, o.MaxConfigSize); err != nil {
		return err
	}
	if o.MaxWeightsSize, err = patchCap("max_weights_size", req.MaxWeightsSize, o.MaxWeightsSize); err != nil {
		return err
	}
	o, err = a.Organisations.SetCaps(r.Context(), o.ID, o.MaxConfigSize, o.MaxWeightsSize)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, a.withCaps(o))
	return nil
}

func patchCap(field string, patch json.RawMessage, current *int64) (*int64, error) {
	if patch == nil {
		return current, nil
	}
	var size *int64
	if err := json.Unmarshal(patch, &size); err != nil {
		return nil, fmt.Errorf("%w: %s must be a number of bytes or null", errInvalidRequest, field)
	}
	if size == nil {
		return nil, nil
	}
	if err := organisation.ValidCap(*size); err != nil {
		return nil, fmt.Errorf("%s: %w", field, err)
	}
	return size, nil
}

func (a routes) withCaps(o organisation.Organisation) organisation.Organisation {
	o.MaxConfigSize = cmp.Or(o.MaxConfigSize, &a.caps.Config)
	o.MaxWeightsSize = cmp.Or(o.MaxWeightsSize, &a.caps.Weights)
	return o
}
