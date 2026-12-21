package api

import (
	"net/http"
	"time"

	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/server/common/web"
)

type subscriptionRequest struct {
	URL string `json:"url"`
}

func (m routes) createSubscription(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req subscriptionRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	created, err := subscription.Create(r.Context(), m.Subscriptions, m.Keys, s.OrganizationID, req.URL, m.plainHTTP)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, created)
	return nil
}

func (m routes) listSubscriptions(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	list, err := subscription.List(r.Context(), m.Subscriptions, s.OrganizationID)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, list)
	return nil
}

func (m routes) getNotificationSettings(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	settings, err := subscription.ReadSettings(r.Context(), m.Subscriptions, s.OrganizationID)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, settings)
	return nil
}

func (m routes) setNotificationSettings(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req subscription.Settings
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	settings, err := subscription.SetRetries(r.Context(), m.Subscriptions, s.OrganizationID, req.Retries)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, settings)
	return nil
}

type replayRequest struct {
	Since time.Time `json:"since"`
}

func (m routes) replaySubscription(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	var req replayRequest
	if err := web.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	replayed, err := subscription.Replay(r.Context(), m.Subscriptions, s.OrganizationID, r.PathValue("subscription_id"), req.Since, time.Now())
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, replayed)
	return nil
}

func (m routes) deleteSubscription(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error {
	if err := subscription.Delete(r.Context(), m.Subscriptions, s.OrganizationID, r.PathValue("subscription_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
