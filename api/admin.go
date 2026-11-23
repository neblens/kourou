package api

import (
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
	writeJSON(w, http.StatusCreated, o)
	return nil
}

func (a routes) listOrganisations(w http.ResponseWriter, r *http.Request) error {
	organisations, err := a.Organisations.List(r.Context())
	if err != nil {
		return err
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
