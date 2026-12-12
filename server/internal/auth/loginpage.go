package auth

import (
	"net/http"
	"strings"

	"github.com/darktama/parentalcontrol/server/internal/web"
)

// serveLogin sends a visitor who already has an admin session straight on
// (to ?next= when it is a safe local path, else /admin) instead of showing
// the passkey button again. Everyone else gets the login page.
func (s *Service) serveLogin(w http.ResponseWriter, r *http.Request) {
	if s.AdminSession(r) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, SafeNext(r.URL.Query().Get("next"), "/admin"), http.StatusSeeOther)
		return
	}
	web.Page("login.html")(w, r)
}

// SafeNext returns next when it is a local absolute path (no scheme, no
// host, no backslash tricks), otherwise def.
func SafeNext(next, def string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") ||
		strings.ContainsAny(next, "\\r\n") || strings.HasPrefix(next, "/v/login.html") {
		return def
	}
	return next
}
