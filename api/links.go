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

	"github.com/neblens/kourou/domain/model"
)

// shortcut: a link keeps working until it expires, up to an hour after its service account is withdrawn, bind links to the account once withdrawal must stop uploads at once.
const linkLifetime = time.Hour

var errInvalidLink = errors.New("invalid or expired link")

type uploadLinks struct {
	key []byte
}

func newUploadLinks(adminKey string) uploadLinks {
	mac := hmac.New(sha256.New, []byte(adminKey))
	mac.Write([]byte("kourou upload links"))
	return uploadLinks{key: mac.Sum(nil)}
}

func (l uploadLinks) signature(modelID, versionID, file, expires string) []byte {
	mac := hmac.New(sha256.New, l.key)
	mac.Write([]byte(modelID + "/" + versionID + "/" + file + "/" + expires))
	return mac.Sum(nil)
}

func (l uploadLinks) url(modelID, versionID, file string, expires time.Time) string {
	e := strconv.FormatInt(expires.Unix(), 10)
	query := url.Values{"expires": {e}, "signature": {hex.EncodeToString(l.signature(modelID, versionID, file, e))}}
	return "/models/" + modelID + "/versions/" + versionID + "/" + file + "?" + query.Encode()
}

func (l uploadLinks) verify(modelID, versionID, file string, query url.Values) bool {
	expires, err := strconv.ParseInt(query.Get("expires"), 10, 64)
	if err != nil || !time.Now().Before(time.Unix(expires, 0)) {
		return false
	}
	got, err := hex.DecodeString(query.Get("signature"))
	return err == nil && hmac.Equal(got, l.signature(modelID, versionID, file, query.Get("expires")))
}

func requireSignedLink(links uploadLinks, next func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := errInvalidLink
		if links.verify(r.PathValue("model_id"), r.PathValue("version_id"), r.PathValue("file"), r.URL.Query()) {
			err = next(w, r)
		}
		if err != nil {
			fail(w, r, err)
		}
	})
}

type signedLinks struct {
	ConfigURL  string    `json:"config_url"`
	WeightsURL string    `json:"weights_url"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func (l uploadLinks) fresh(modelID, versionID string) signedLinks {
	expires := time.Now().Add(linkLifetime).Truncate(time.Second).UTC()
	return signedLinks{l.url(modelID, versionID, model.FileConfig, expires), l.url(modelID, versionID, model.FileWeights, expires), expires}
}
