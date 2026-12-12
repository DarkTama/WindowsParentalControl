package chat

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// The core never decides who someone is: Env.Authenticate does. Every handler
// takes the person id from the Principal it returns, never from the request.

type errBody struct {
	Code string `json:"code"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, errBody{Code: code})
}

// decode reads a small JSON body (at most 64 KiB). It writes the error itself.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOrigin is the default CSRF check: the Origin header names this host, or
// (without Origin) the browser says the request is same-origin.
func sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
	}
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

// who answers 401 (not signed in), 403 (bad origin on an unsafe method) or
// returns the caller. A disabled person is not signed in.
func (c *Core) who(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	if !isSafeMethod(r.Method) {
		check := c.env.CheckOrigin
		if check == nil {
			check = sameOrigin
		}
		if !check(r) {
			fail(w, http.StatusForbidden, "origin")
			return Principal{}, false
		}
	}
	p, ok := c.env.Authenticate(r)
	if !ok || p.PersonID <= 0 {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return Principal{}, false
	}
	if p.NeedsPin {
		fail(w, http.StatusLocked, "pin_required")
		return Principal{}, false
	}
	var off int
	if err := c.env.DB.QueryRowContext(r.Context(), `SELECT disabled_at IS NOT NULL FROM chat_person WHERE id=?`, p.PersonID).Scan(&off); err != nil || off != 0 {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return Principal{}, false
	}
	return p, true
}

// Who authenticates a request for other files of the core (images, the
// WebSocket hub). It writes the error response itself.
func (c *Core) Who(w http.ResponseWriter, r *http.Request) (Principal, bool) { return c.who(w, r) }

// perCore keeps small per-Core state without widening the Core struct that
// other files edit.
var perCore sync.Map // *Core -> *coreState

func (c *Core) state() *coreState {
	if v, ok := perCore.Load(c); ok {
		return v.(*coreState)
	}
	v, _ := perCore.LoadOrStore(c, newCoreState(c))
	return v.(*coreState)
}
