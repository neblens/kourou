package api

import (
	"net/http"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/links"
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
		_, err := m.verifier.Check(r.Context(), links.Upload, fileRef(r), r.URL.Query(), time.Now())
		if err == nil {
			err = next(w, r)
		}
		if err != nil {
			fail(w, r, err)
		}
	})
}
