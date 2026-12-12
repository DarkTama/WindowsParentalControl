package tunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

// Hooks other packages set from their own Register (tunnel cannot import
// auth, devices or web). They are read per request, so set them before
// serving. Nil means the safe default named on each.
var (
	// Identify tells who is calling. Default: anon (so nothing but the public
	// routes is reachable). Only auth/devices may return admin or child.
	Identify func(r *http.Request) app.Identity
	// CheckOrigin is the CSRF check for unsafe methods. Default: the Origin
	// header must be present and name this site (PCS_ORIGIN or the Host).
	CheckOrigin func(r *http.Request) bool
	// EnrolHook makes the passkey enrolment URL for POST /api/pc/enroll.
	// Nil answers 501.
	EnrolHook func(ctx context.Context) (string, error)
	// OfflineHook may answer a child/admin request itself while the PC is off
	// (offline queue). It returns true when it wrote the response.
	OfflineHook func(w http.ResponseWriter, r *http.Request, id app.Identity) bool
	// OnHello runs after the welcome was sent, so the queue can be flushed.
	// send writes any wire message (a Queue) to that PC.
	OnHello func(ctx context.Context, pcID string, send func(v any) error)
	// OnAck runs for every ack from the PC.
	OnAck func(ctx context.Context, pcID string, a Ack)
	// OnGone runs after the current PC disconnected (not when a newer
	// connection replaced it), so clients can show the PC as offline.
	OnGone func(pcID string)
)

// OpHandler answers a PC to VPS call.
type OpHandler func(ctx context.Context, pcID string, args json.RawMessage) (any, error)

var (
	opMu sync.RWMutex
	ops  = map[string]OpHandler{}
)

// RegisterOp sets the handler for a PC to VPS RPC op (link.create, ...).
func RegisterOp(op string, h OpHandler) {
	opMu.Lock()
	defer opMu.Unlock()
	ops[op] = h
}

func opFor(op string) OpHandler {
	opMu.RLock()
	defer opMu.RUnlock()
	return ops[op]
}

func identify(r *http.Request) app.Identity {
	if Identify != nil {
		return Identify(r)
	}
	return app.Identity{Role: RoleAnon}
}

func (s *Server) checkOrigin(r *http.Request) bool {
	if CheckOrigin != nil {
		return CheckOrigin(r)
	}
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return false
	}
	if s.d.Cfg.Origin != "" && strings.EqualFold(o, s.d.Cfg.Origin) {
		return true
	}
	i := strings.Index(o, "://")
	return i > 0 && strings.EqualFold(o[i+3:], r.Host)
}
