package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/neblens/kourou/core/devices"
	"github.com/neblens/kourou/server/common/web"
)

// a browser sends its Origin lowercase and without the default port, so any other spelling would never match
var defaultPorts = map[string]string{"https": "443", "http": "80"}

func parseUploadOrigins(raw string) ([]string, error) {
	var origins []string
	for origin := range strings.SplitSeq(raw, ",") {
		if origin = strings.TrimSpace(origin); origin == "" {
			continue
		}
		u, err := devices.ParseURL(origin)
		if err != nil || u.Scheme+"://"+u.Host != origin || strings.Contains(origin, "*") || origin != strings.ToLower(origin) || u.Port() == defaultPorts[u.Scheme] {
			return nil, fmt.Errorf("API_UPLOAD_ORIGINS: %q is not https://<host>[:<port>], or http:// to localhost", origin)
		}
		origins = append(origins, origin)
	}
	return origins, nil
}

// shortcut: the per-IP limiter at the root answers 429 without CORS headers, so a browser sees a network error and retries it as a stall; move CORS above the limiter if that shows up
func allowUploadOrigins(origins []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); slices.Contains(origins, origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Expose-Headers", "Range, Retry-After")
			w.Header().Set("Vary", "Origin")
		}
		next.ServeHTTP(w, r)
	})
}

func preflightUpload(origins []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if !slices.Contains(origins, origin) {
			web.NotFound(w, r)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", http.MethodPut)
		w.Header().Set("Access-Control-Allow-Headers", "Content-Range, Content-Type")
		w.Header().Set("Access-Control-Max-Age", "600")
		w.Header().Set("Vary", "Origin")
		w.WriteHeader(http.StatusNoContent)
	}
}
