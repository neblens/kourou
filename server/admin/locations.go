package admin

import (
	"net/http"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/web"
)

func (a routes) createLocation(w http.ResponseWriter, r *http.Request) error {
	var req location.Declaration
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	l, err := location.Create(r.Context(), a.Locations, a.Keys, a.Install, req)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, l)
	return nil
}

func (a routes) listLocations(w http.ResponseWriter, r *http.Request) error {
	return web.WritePage(w, r, model.ValidID, func(l location.Location) string { return l.ID }, func(after string, limit int) ([]location.Location, error) {
		return a.Locations.List(r.Context(), after, limit)
	})
}

func (a routes) patchLocation(w http.ResponseWriter, r *http.Request) error {
	var req location.CredentialPairs
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	l, err := location.SetCredentials(r.Context(), a.Locations, a.Keys, a.Install, r.PathValue("name"), req)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, l)
	return nil
}

func (a routes) deleteLocation(w http.ResponseWriter, r *http.Request) error {
	if err := location.Delete(r.Context(), a.Locations, r.PathValue("name")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
