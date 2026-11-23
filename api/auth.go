package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/neblens/kourou/domain/serviceaccount"
)

type serviceAccountHandler func(w http.ResponseWriter, r *http.Request, s serviceaccount.ServiceAccount) error

type adminHandler func(w http.ResponseWriter, r *http.Request) error

func bearer(r *http.Request) string {
	scheme, key, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return key
}

func requireServiceAccount(serviceAccounts serviceaccount.Repository, next serviceAccountHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := bearer(r)
		if key == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s, err := serviceaccount.Authenticate(r.Context(), serviceAccounts, key)
		if errors.Is(err, serviceaccount.ErrUnauthenticated) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		if err := next(w, r, s); err != nil {
			fail(w, r, err)
		}
	})
}

func requireAdmin(adminKey string, next adminHandler) http.Handler {
	want := sha256.Sum256([]byte(adminKey))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(bearer(r)))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := next(w, r); err != nil {
			fail(w, r, err)
		}
	})
}
