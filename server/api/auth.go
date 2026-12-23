package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/web"
)

type serviceAccountHandler func(w http.ResponseWriter, r *http.Request, s serviceaccount.Authenticated) error

func bearer(r *http.Request) string {
	scheme, key, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return key
}

func (m routes) authed(tier web.Tier, next serviceAccountHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := bearer(r)
		if key == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s, err := serviceaccount.Authenticate(r.Context(), m.ServiceAccounts, key)
		if errors.Is(err, serviceaccount.ErrUnauthenticated) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err != nil {
			web.Fail(w, r, err)
			return
		}
		web.Identify(r.Context(), web.Caller{Organization: s.OrganizationID, ServiceAccount: s.ID})
		if err := m.spend(r.Context(), budgets(tier, s.ID, s.OrganizationID, s.RateLimits)); err != nil {
			web.Fail(w, r, err)
			return
		}
		if err := next(w, r, s); err != nil {
			web.Fail(w, r, err)
		}
	})
}
