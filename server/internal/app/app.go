// Package app holds what every server package shares: the dependency bundle,
// the tunnel interface, limits and the outer HTTP handler. It imports none of
// auth, devices or tunnel (they import app), so main wires them together.
package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/config"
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
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte("ok\n"))
	})
	return SecurityHeaders(mux)
}

// SecurityHeaders sets the headers of spec section 3 on every response.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("Content-Security-Policy", "default-src 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}
