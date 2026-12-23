package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type tagRequest struct {
	Value string `json:"value"`
	tagLimitRequest
}

type tagLimitRequest struct {
	StorageLimit  json.RawMessage `json:"storage_limit"`
	DownloadLimit json.RawMessage `json:"download_limit"`
}

func (req tagLimitRequest) limits() (model.TagLimits, error) {
	storage, err := web.ParseLimit("storage_limit", req.StorageLimit)
	if err != nil {
		return model.TagLimits{}, err
	}
	download, err := web.ParseLimit("download_limit", req.DownloadLimit)
	return model.TagLimits{Storage: storage, Download: download}, err
}

type tagList []model.Tag

func (l *tagList) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	open, err := d.Token()
	if err == nil && open == nil {
		return nil
	}
	if open != json.Delim('{') {
		return errors.New("tags must be an object")
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return err
		}
		value, err := d.Token()
		text, ok := value.(string)
		if err != nil || !ok {
			return errors.New("tag values must be strings")
		}
		*l = append(*l, model.Tag{Key: key.(string), Value: text})
	}
	return nil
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
	limits, err := req.limits()
	if err != nil {
		return err
	}
	if err := model.SetTag(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id"), model.Tag{Key: r.PathValue("key"), Value: req.Value}, limits); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) removeTag(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := model.RemoveTag(r.Context(), m.Models, s.OrganizationID, r.PathValue("model_id"), r.PathValue("key")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m routes) setTagLimits(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req tagLimitRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.StorageLimit == nil && req.DownloadLimit == nil {
		return fmt.Errorf("%w: set storage_limit, download_limit or both", web.ErrInvalidRequest)
	}
	limits, err := req.limits()
	if err != nil {
		return err
	}
	if err := model.SetTagLimits(r.Context(), m.Models, s.OrganizationID, model.Tag{Key: r.PathValue("key"), Value: r.PathValue("value")}, limits); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func monthRange(r *http.Request) (first, last time.Time, err error) {
	query := r.URL.Query()
	return organization.ParseMonthRange(query.Get("from"), query.Get("to"), time.Now())
}

func (m routes) keyStorage(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	first, last, err := monthRange(r)
	if err != nil {
		return err
	}
	storage, err := model.StorageByKey(r.Context(), m.Models, s.OrganizationID, r.PathValue("key"), first, last)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, storage)
	return nil
}

func (m routes) tagStorage(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	first, last, err := monthRange(r)
	if err != nil {
		return err
	}
	storage, err := model.StorageByTag(r.Context(), m.Models, s.OrganizationID, model.Tag{Key: r.PathValue("key"), Value: r.PathValue("value")}, first, last)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, storage)
	return nil
}

func (m routes) storage(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	storage, err := model.ReadStorage(r.Context(), m.Models, s.OrganizationID, s.StorageLimit, m.DefaultRegion)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, storage)
	return nil
}
