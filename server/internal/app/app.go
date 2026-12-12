// Package app holds what every server package shares: the dependency bundle,
// the tunnel interface, limits and the outer HTTP handler. It imports none of
// auth, devices or tunnel (they import app), so main wires them together.
package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/ratelimit"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

// Identity is who the VPS says is calling the PC (wire shape, see tunnel).
type Identity struct {
	Role     string `json:"role"`
	ChildSid string `json:"childSid,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
}

// Req is an HTTP request to replay on the PC.
type Req struct {
	Method   string
	Path     string
	Query    string
	Headers  map[string]string
	Body     []byte
	Identity Identity
}

// Res is the PC's answer.
type Res struct {
	Status  int
	Headers map[string]string
	Body    []byte
}

// TunnelAPI is what the rest of the server needs from the PC connection.
type TunnelAPI interface {
	Online() bool
	Forward(ctx context.Context, r Req) (Res, error)
	// Call is an RPC to the PC that waits for the reply.
	Call(ctx context.Context, op string, args any) (json.RawMessage, error)
	// Notify is an RPC to the PC that does not wait for the reply data.
	Notify(ctx context.Context, op string, args any) error
}

// Limits are the security values of the spec. They are values, not literals
// scattered in handlers; tests can shrink them.
type Limits struct {
	LinkToken       time.Duration
	EnrollToken     time.Duration
	PairCode        time.Duration
	PairCodeTries   int
	AdminSession    time.Duration
	AdminRemember   time.Duration
	DeviceCookie    time.Duration
	DevicesPerChild int
	LinkTokensPerHr int
	QueuePerChild   int
	QueuePerPC      int
	QueueLife       time.Duration
	TunnelPing      time.Duration
	TunnelDead      time.Duration
	MaxMessageBytes int
	MaxBodyBytes    int
	MaxRequestBody  int
}

// DefaultLimits returns the values fixed in the plan's Global Constraints.
func DefaultLimits() Limits {
	return Limits{
		LinkToken: 2 * time.Minute, EnrollToken: 10 * time.Minute, PairCode: 15 * time.Minute, PairCodeTries: 5,
		AdminSession: 12 * time.Hour, AdminRemember: 30 * 24 * time.Hour, DeviceCookie: 400 * 24 * time.Hour,
		DevicesPerChild: 5, LinkTokensPerHr: 5, QueuePerChild: 5, QueuePerPC: 20, QueueLife: 24 * time.Hour,
		TunnelPing: 20 * time.Second, TunnelDead: 45 * time.Second,
		MaxMessageBytes: 6 << 20, MaxBodyBytes: 4 << 20, MaxRequestBody: 1 << 20,
	}
}

// Deps is handed to every Register function.
type Deps struct {
	Cfg    config.Config
	DB     *store.DB
	Log    *slog.Logger
	Tunnel TunnelAPI
	Limits Limits
	Now    func() time.Time
}

// Handler returns the outer handler: /healthz on mux's parent, then mux, all
// wrapped with the security headers. The caller registers auth, devices and
// tunnel on mux first (see cmd/pcserver), because app cannot import them.
func Handler(d Deps, mux *http.ServeMux) http.Handler {
	hz := &healthz{d: d, lim: ratelimit.New(ratelimit.PerMinute(30), 30)}
	mux.HandleFunc("GET /healthz", hz.serve)
	return SecurityHeadersFor(d.Cfg.Domain, mux)
}

// healthz answers "ok" for the container HEALTHCHECK. With ?deep=1 it also
// runs SELECT 1 and a small write-and-remove probe in the data directory, and
// answers 503 "unhealthy" with a bare code (db or disk) when one fails.
type healthz struct {
	d   Deps
	lim *ratelimit.Limiter
}

func (h *healthz) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("deep") != "1" {
		w.Write([]byte("ok\n"))
		return
	}
	ip := r.RemoteAddr
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	if ok, wait := h.lim.Allow(ip); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("rate_limited\n"))
		return
	}
	if code := h.probe(r.Context()); code != "" {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("unhealthy " + code + "\n"))
		return
	}
	w.Write([]byte("ok\n"))
}

// probe returns "" when healthy, else "db" or "disk". It never reports more.
func (h *healthz) probe(ctx context.Context) string {
	if h.d.DB == nil {
		return "db"
	}
	var one int
	if err := h.d.DB.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		return "db"
	}
	f, err := os.CreateTemp(h.d.Cfg.DataDir, ".healthz-*")
	if err != nil {
		return "disk"
	}
	name := f.Name()
	_, werr := f.Write([]byte("ok"))
	cerr := f.Close()
	rerr := os.Remove(name)
	if werr != nil || cerr != nil || rerr != nil {
		return "disk"
	}
	return ""
}

// chatPageCSP is added on top of the default for the chat app, the PC-session
// page and their assets: images from blob: and data:, the same-origin
// WebSocket, the service worker and the manifest, and no framing.
func chatPageCSP(domain string) string {
	connect := "'self'"
	if domain != "" {
		connect += " wss://" + domain
	}
	return "default-src 'self'; img-src 'self' blob: data:; connect-src " + connect +
		"; worker-src 'self'; manifest-src 'self'; frame-ancestors 'none'"
}

// ChatRoute reports whether a path belongs to the chat app: the page, the PC
// session page, the service worker, the manifest and their assets.
func ChatRoute(path string) bool {
	switch path {
	case "/chat", "/pc", "/sw.js", "/manifest.webmanifest":
		return true
	}
	return strings.HasPrefix(path, "/chat/") || strings.HasPrefix(path, "/v/assets/chat/") || strings.HasPrefix(path, "/v/assets/fam/")
}

// SecurityHeaders sets the headers of spec section 3 on every response, with
// the websocket host taken from the request.
func SecurityHeaders(next http.Handler) http.Handler { return SecurityHeadersFor("", next) }

// SecurityHeadersFor is SecurityHeaders per route: the default policy is
// default-src 'self' only; chat routes widen it as chatPageCSP says; stored
// images are served inert (nothing may run or load from them).
func SecurityHeadersFor(domain string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Strict-Transport-Security", "max-age=31536000")
		switch p := r.URL.Path; {
		case strings.HasPrefix(p, "/api/chat/img/"):
			h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		case ChatRoute(p):
			host := domain
			if host == "" {
				host = r.Host
			}
			h.Set("Content-Security-Policy", chatPageCSP(host))
		default:
			h.Set("Content-Security-Policy", "default-src 'self'")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		// A CDN in front (Cloudflare) must never keep a copy: a cached sw.js or chat module kept phones on
		// broken code for hours. These headers reach only the CDN; the browser still follows Cache-Control.
		h.Set("CDN-Cache-Control", "no-store")
		h.Set("Cloudflare-CDN-Cache-Control", "no-store")
		setLangCookie(w, r)
		next.ServeHTTP(w, r)
	})
}

// defaultLang is the admin's language preset ("id" or "en"), sent by the PC
// with fam.settings.set. Empty until the PC has said.
var defaultLang atomic.Value

// LangCookie is the cookie the VPS pages read for their default language. It
// is not HttpOnly on purpose: the pages' scripts read it. A visitor's own
// choice (localStorage pc.lang) still wins.
const LangCookie = "pc_dl"

// SetDefaultLang stores the admin's language; anything else than "en" is "id".
func SetDefaultLang(l string) {
	if l != "en" {
		l = "id"
	}
	defaultLang.Store(l)
}

// DefaultLang is the admin's language, "" when unknown.
func DefaultLang() string {
	l, _ := defaultLang.Load().(string)
	return l
}

func setLangCookie(w http.ResponseWriter, r *http.Request) {
	l := DefaultLang()
	if l == "" {
		return
	}
	if c, err := r.Cookie(LangCookie); err == nil && c.Value == l {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: LangCookie, Value: l, Path: "/", MaxAge: 365 * 24 * 3600, Secure: true, SameSite: http.SameSiteLaxMode})
}
