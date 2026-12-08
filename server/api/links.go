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

// shortcut: a link keeps working until it expires, up to an hour after its service account is withdrawn, bind links to the account once withdrawal must stop uploads at once.
const linkLifetime = time.Hour

var errInvalidLink = errors.New("invalid or expired link")

type uploadLinks struct {
	key []byte
}

func newUploadLinks(linkKey string) uploadLinks {
	mac := hmac.New(sha256.New, []byte(linkKey))
	mac.Write([]byte("kourou upload links"))
	return uploadLinks{key: mac.Sum(nil)}
}

func fileRef(r *http.Request) model.FileRef {
	return model.FileRef{ModelID: r.PathValue("model_id"), VersionID: r.PathValue("version_id"), BuildID: r.PathValue("build_id")}
}

func filePath(f model.FileRef) string {
	versionPath := "/models/" + f.ModelID + "/versions/" + f.VersionID
	if f.BuildID != "" {
		return versionPath + "/builds/" + f.BuildID + "/file"
	}
	return versionPath + "/archive"
}

func (l uploadLinks) signature(f model.FileRef, expires string) []byte {
	mac := hmac.New(sha256.New, l.key)
	// an archive link signs the same input as before builds, so links issued before an upgrade still verify
	file := model.FileArchive
	if f.BuildID != "" {
		file = "builds/" + f.BuildID
	}
	mac.Write([]byte(f.ModelID + "/" + f.VersionID + "/" + file + "/" + expires))
	return mac.Sum(nil)
}

func (l uploadLinks) url(f model.FileRef, expires time.Time) string {
	e := strconv.FormatInt(expires.Unix(), 10)
	query := url.Values{"expires": {e}, "signature": {hex.EncodeToString(l.signature(f, e))}}
	return filePath(f) + "?" + query.Encode()
}

func (l uploadLinks) verify(f model.FileRef, query url.Values) bool {
	expires, err := strconv.ParseInt(query.Get("expires"), 10, 64)
	if err != nil || !time.Now().Before(time.Unix(expires, 0)) {
		return false
	}
	got, err := hex.DecodeString(query.Get("signature"))
	return err == nil && hmac.Equal(got, l.signature(f, query.Get("expires")))
}

func requireSignedLink(links uploadLinks, next func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := errInvalidLink
		if links.verify(fileRef(r), r.URL.Query()) {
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

func (l uploadLinks) fresh(f model.FileRef) signedLink {
	expires := time.Now().Add(linkLifetime).Truncate(time.Second).UTC()
	return signedLink{l.url(f, expires), expires}
}
