package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/neblens/kourou/core/domain/serviceaccount"
)

type serviceAccountHandler func(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error

func bearer(r *http.Request) string {
	scheme, key, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return key
}

func requireServiceAccount(serviceAccounts serviceaccount.Authenticator, next serviceAccountHandler) http.Handler {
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
