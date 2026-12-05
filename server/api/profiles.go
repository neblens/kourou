package api

import (
	"net/http"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type profileRequest struct {
	Name         string `json:"name"`
	Runtime      string `json:"runtime"`
	Quantization string `json:"quantization"`
}

func (m routes) createProfile(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	var req profileRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := web.ValidName(req.Name); err != nil {
		return err
	}
	created, err := model.CreateProfile(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), model.Profile{Name: req.Name, Runtime: req.Runtime, Quantization: req.Quantization})
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusCreated, created)
	return nil
}

func (m routes) listProfiles(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	profiles, err := model.ListProfiles(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, profiles)
	return nil
}

func (m routes) deleteProfile(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	if err := model.DeleteProfile(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), r.PathValue("profile_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) listBuilds(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error {
	builds, err := model.ListBuilds(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), r.PathValue("version_id"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, http.StatusOK, builds)
	return nil
}
