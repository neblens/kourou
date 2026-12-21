package kourou

import (
	"net/http"

	"github.com/neblens/kourou/server/common/links"
)

type routes struct{ verifier links.Verifier }

func (rt routes) authed(next http.HandlerFunc) http.Handler      { return next }
func (rt routes) requireCert(next http.HandlerFunc) http.Handler { return next }
func withDeadline(next http.Handler) http.Handler                { return next }

func (rt routes) serveFile(w http.ResponseWriter, r *http.Request) {
	if _, err := rt.verifier.Check(r.URL.Query()); err != nil {
		w.WriteHeader(http.StatusForbidden)
	}
}

func serve(w http.ResponseWriter, r *http.Request) {}

func newHandler(rt routes) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /v1/models", rt.authed(serve))                                   // GOOD
	mux.Handle("GET /admin/install/diagnostic", withDeadline(rt.requireCert(serve))) // GOOD
	mux.HandleFunc("GET /v1/builds/{id}/file", func(w http.ResponseWriter, r *http.Request) {
		rt.serveFile(w, r)
	}) // GOOD: signed link
	mux.HandleFunc("OPTIONS /v1/builds/{id}/file", serve)                               // GOOD: preflight
	mux.HandleFunc("GET /healthz", serve)                                               // GOOD: not an API route
	mux.HandleFunc("GET /v1/formats", serve)                                            // BAD
	mux.Handle("DELETE /admin/operators/{name}", withDeadline(http.HandlerFunc(serve))) // BAD
	return mux
}
