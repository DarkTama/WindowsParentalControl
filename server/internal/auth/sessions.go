package auth

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

// Cookie names are fixed by the spec.
const (
	AdminCookie = "__Host-pc_admin"
)

func nowOf(d app.Deps) time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// audit writes a row; failures are logged, never returned (it must not block a response).
func audit(d app.Deps, actor, action, detail string) {
	if _, err := d.DB.Exec(`INSERT INTO audit(at, actor, action, detail) VALUES(?,?,?,?)`, nowOf(d).Unix(), actor, action, detail); err != nil {
		d.Log.Error("audit write", "action", action, "err", err)
	}
}

// startSession stores a new admin session and sets the cookie. The lifetime is
// absolute: 12 h, or 30 days with remember; use never extends it.
func (s *Service) startSession(w http.ResponseWriter, r *http.Request, remember bool) error {
	raw := store.Token(32)
	life := s.d.Limits.AdminSession
	rem := 0
	if remember {
		life, rem = s.d.Limits.AdminRemember, 1
	}
	now := nowOf(s.d)
	ua := r.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	_, err := s.d.DB.Exec(`INSERT INTO admin_sessions(token_hash, created_at, expires_at, remember, user_agent, last_ip) VALUES(?,?,?,?,?,?)`,
		store.Hash(raw), now.Unix(), now.Add(life).Unix(), rem, ua, ipPrefix(s.ClientIP(r)))
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: AdminCookie, Value: raw, Path: "/", MaxAge: int(life.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	return nil
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// Identify reports whether the request carries a live admin session, and its
// id (the stored hash, not the secret).
func Identify(d app.Deps, r *http.Request) (admin bool, sessionID string) {
	c, err := r.Cookie(AdminCookie)
	if err != nil || c.Value == "" {
		return false, ""
	}
	h := store.Hash(c.Value)
	var exp int64
	err = d.DB.QueryRow(`SELECT expires_at FROM admin_sessions WHERE token_hash=?`, h).Scan(&exp)
	if err != nil || nowOf(d).Unix() >= exp {
		return false, ""
	}
	return true, h
}

// RequireAdmin passes only requests with a live admin session: pages get a
// redirect to the login page, /api/ calls get 401.
func RequireAdmin(d app.Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, _ := Identify(d, r); ok {
				next.ServeHTTP(w, r)
				return
			}
			if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" || r.Method != http.MethodGet {
				fail(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			next2 := "/v/login.html"
			if r.URL.Path != "" && r.URL.Path != "/" {
				q := r.URL.Path
				if r.URL.RawQuery != "" {
					q += "?" + r.URL.RawQuery
				}
				next2 += "?next=" + url.QueryEscape(q)
			}
			http.Redirect(w, r, next2, http.StatusFound)
		})
	}
}

// RevokeAllSessions deletes every admin session and returns how many there were.
func RevokeAllSessions(ctx context.Context, d app.Deps) (int64, error) {
	hashes := listSessionHashes(ctx, d, `SELECT token_hash FROM admin_sessions`)
	res, err := d.DB.ExecContext(ctx, `DELETE FROM admin_sessions`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	for _, h := range hashes {
		credentialGone(ctx, d, h)
	}
	audit(d, "cli", "sessions.revoke_all", "")
	return n, nil
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if ok, id := Identify(s.d, r); ok {
		s.d.DB.Exec(`DELETE FROM admin_sessions WHERE token_hash=?`, id)
		credentialGone(r.Context(), s.d, id)
	}
	clearCookie(w, AdminCookie)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Service) session(w http.ResponseWriter, r *http.Request) {
	ok, _ := Identify(s.d, r)
	writeJSON(w, http.StatusOK, map[string]bool{"signedIn": ok})
}

// purgeExpired removes expired sessions and enrolment tokens; called on login.
func purgeExpired(d app.Deps) {
	n := nowOf(d).Unix()
	hashes := listSessionHashes(context.Background(), d, `SELECT token_hash FROM admin_sessions WHERE expires_at<=?`, n)
	d.DB.Exec(`DELETE FROM admin_sessions WHERE expires_at<=?`, n)
	for _, h := range hashes {
		credentialGone(context.Background(), d, h)
	}
	d.DB.Exec(`DELETE FROM enroll_tokens WHERE expires_at<=? OR used_at IS NOT NULL AND used_at<?`, n, n-86400)
}

func listSessionHashes(ctx context.Context, d app.Deps, query string, args ...any) []string {
	rows, err := d.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if rows.Scan(&h) == nil && h != "" {
			out = append(out, h)
		}
	}
	return out
}

func credentialGone(ctx context.Context, d app.Deps, credentialID string) {
	if credentialID == "" {
		return
	}
	if OnCredentialGone != nil {
		OnCredentialGone(credentialID)
		return
	}
	_, _ = d.DB.ExecContext(ctx, `DELETE FROM chat_push WHERE credential_id=?`, credentialID)
}
