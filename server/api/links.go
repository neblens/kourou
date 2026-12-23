package api

import (
	"net/http"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/links"
	"github.com/neblens/kourou/server/common/web"
)

const uploadLinkLifetime = time.Hour

type signedLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func fileRef(r *http.Request) model.FileRef {
	return model.FileRef{ModelID: r.PathValue("model_id"), VersionID: r.PathValue("version_id"), BuildID: r.PathValue("build_id")}
}

func (m routes) uploadLink(s serviceaccount.Authenticated, f model.FileRef) signedLink {
	return m.signedLink("", links.Upload, s, f, uploadLinkLifetime)
}

func (m routes) downloadLink(s serviceaccount.Authenticated, f model.FileRef, lifetime time.Duration) signedLink {
	return m.signedLink(m.DevicesURL, links.Download, s, f, lifetime)
}

func (m routes) signedLink(base string, purpose links.Purpose, s serviceaccount.Authenticated, f model.FileRef, lifetime time.Duration) signedLink {
	expires := time.Now().Add(lifetime).Truncate(time.Second).UTC()
	return signedLink{m.signer.URL(base, links.Link{Purpose: purpose, OrganizationID: s.OrganizationID, ServiceAccountID: s.ID, File: f, ExpiresAt: expires}), expires}
}

func (m routes) requireUploadLink(next func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		link, err := m.verifier.Check(r.Context(), links.Upload, fileRef(r), r.URL.Query(), time.Now())
		if err != nil {
			web.Fail(w, r, err)
			return
		}
		// shortcut: two extra queries per chunk, this one and its count, cache this one if chunk traffic shows on the database
		rates, err := m.ServiceAccounts.RateLimits(r.Context(), link.OrganizationID)
		if err != nil {
			web.Fail(w, r, err)
			return
		}
		if err := m.spend(r.Context(), budgets(m.limits.chunk, link.ServiceAccountID, link.OrganizationID, rates)); err != nil {
			web.Fail(w, r, err)
			return
		}
		if err := next(w, r); err != nil {
			web.Fail(w, r, err)
		}
	})
}
