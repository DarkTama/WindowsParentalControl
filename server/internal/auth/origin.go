package auth

import (
	"net/http"

	"github.com/darktama/parentalcontrol/server/internal/config"
)

// CheckOrigin is the CSRF check for state-changing requests: the Origin header
// must equal the site origin; when there is no Origin, Sec-Fetch-Site must be
// same-origin; otherwise false. A wrong Origin never falls back.
func CheckOrigin(cfg config.Config, r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return o == cfg.Origin
	}
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

// CSRF rejects POST, PUT, PATCH and DELETE that fail CheckOrigin with 403.
func CSRF(cfg config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if !CheckOrigin(cfg, r) {
					fail(w, http.StatusForbidden, "origin")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
