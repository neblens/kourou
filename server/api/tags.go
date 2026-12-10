package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type tagRequest struct {
	Value string `json:"value"`
}

type tagLimitRequest struct {
	StorageLimit json.RawMessage `json:"storage_limit"`
}

func tagFilter(r *http.Request) (model.Tag, error) {
	query := r.URL.Query()
	if !query.Has("tag") {
		return model.Tag{}, nil
	}
	key, value, found := strings.Cut(query.Get("tag"), "=")
	if !found || key+value == "" {
		return model.Tag{}, fmt.Errorf("%w: tag must be key=value", web.ErrInvalidRequest)
	}
	return model.Tag{Key: key, Value: value}, nil
}

func (m routes) setTag(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req tagRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := model.SetTag(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), model.Tag{Key: r.PathValue("key"), Value: req.Value}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) removeTag(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.RemoveTag(r.Context(), m.Models, s.OrganisationID, r.PathValue("model_id"), r.PathValue("key")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) setTagLimit(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req tagLimitRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	limit, err := web.ParseLimit("storage_limit", req.StorageLimit)
	if err != nil {
		return err
	}
	if err := model.SetTagLimit(r.Context(), m.Models, s.OrganisationID, model.Tag{Key: r.PathValue("key"), Value: r.PathValue("value")}, limit); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) keyStorage(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	storage, err := model.StorageByKey(r.Context(), m.Models, s.OrganisationID, r.PathValue("key"))
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, storage)
	return nil
}

func (m routes) tagStorage(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	storage, err := model.StorageByTag(r.Context(), m.Models, s.OrganisationID, model.Tag{Key: r.PathValue("key"), Value: r.PathValue("value")})
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, storage)
	return nil
}

func (m routes) storage(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	storage, err := model.ReadStorage(r.Context(), m.Models, s.OrganisationID, s.StorageLimit)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, storage)
	return nil
}
