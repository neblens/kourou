package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const uploadLinkLifetime = time.Hour

const (
	uploadPurpose   = "kourou upload links"
	downloadPurpose = "kourou download links"
)

var errInvalidLink = errors.New("invalid or expired link")

// shortcut: a link keeps working until it expires, up to a day after its service account is withdrawn, bind links to the account once withdrawal must stop transfers at once.
type links struct {
	key []byte
}

func newLinks(linkKey, purpose string) links {
	mac := hmac.New(sha256.New, []byte(linkKey))
	mac.Write([]byte(purpose))
	return links{key: mac.Sum(nil)}
}

func fileRef(r *http.Request) model.FileRef {
	return model.FileRef{ModelID: r.PathValue("model_id"), VersionID: r.PathValue("version_id"), BuildID: r.PathValue("build_id")}
}

func filePath(f model.FileRef) string {
	return "/models/" + f.ModelID + "/versions/" + f.VersionID + "/builds/" + f.BuildID + "/file"
}

func (l links) signature(org string, f model.FileRef, expires string) []byte {
	mac := hmac.New(sha256.New, l.key)
	if org != "" {
		mac.Write([]byte(org + "/"))
	}
	mac.Write([]byte(f.ModelID + "/" + f.VersionID + "/builds/" + f.BuildID + "/" + expires))
	return mac.Sum(nil)
}

func (l links) url(org string, f model.FileRef, expires time.Time) string {
	e := strconv.FormatInt(expires.Unix(), 10)
	query := url.Values{"expires": {e}, "signature": {hex.EncodeToString(l.signature(org, f, e))}}
	if org != "" {
		query.Set("org", org)
	}
	return filePath(f) + "?" + query.Encode()
}

func (l links) verify(f model.FileRef, query url.Values) bool {
	expires, err := strconv.ParseInt(query.Get("expires"), 10, 64)
	if err != nil || !time.Now().Before(time.Unix(expires, 0)) {
		return false
	}
	got, err := hex.DecodeString(query.Get("signature"))
	return err == nil && hmac.Equal(got, l.signature(query.Get("org"), f, query.Get("expires")))
}

func requireSignedLink(l links, next func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := errInvalidLink
		if l.verify(fileRef(r), r.URL.Query()) {
			err = next(w, r)
		}
		if err != nil {
			fail(w, r, err)
		}
	})
}

type signedLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (l links) fresh(org string, f model.FileRef, lifetime time.Duration) signedLink {
	expires := time.Now().Add(lifetime).Truncate(time.Second).UTC()
	return signedLink{l.url(org, f, expires), expires}
}
