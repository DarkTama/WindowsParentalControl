package auth

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/darktama/parentalcontrol/server/internal/devices"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

// wireTunnel sets the tunnel hooks this package owns and registers its RPC ops.
// The hooks are package variables, so the last Register wins (one per process).
// tunnel.Identify is not set here: devices composes the admin session and the
// device cookie.
func (s *Service) wireTunnel() {
	d := s.d
	devices.AdminSession = s.AdminSession
	devices.RequireAdmin = RequireAdmin(d)
	tunnel.CheckOrigin = func(r *http.Request) bool { return CheckOrigin(d.Cfg, r) }
	tunnel.EnrolHook = func(ctx context.Context) (string, error) {
		res, err := EnrolFromPC(ctx, d, "pc")
		if err != nil {
			return "", err
		}
		return res["url"], nil
	}
	for op, h := range RPCHandlers(d) {
		h := h
		tunnel.RegisterOp(op, func(ctx context.Context, _ string, args json.RawMessage) (any, error) {
			return h(ctx, args)
		})
	}
}

// AdminSession reports whether the request carries a live admin session.
func (s *Service) AdminSession(r *http.Request) bool {
	ok, _ := Identify(s.d, r)
	return ok
}

// OnAdminEnrolled runs after a passkey was stored (the first one makes the
// admin exist). The family layer sets it to create the admin's chat person.
// Nil is fine.
var OnAdminEnrolled func(ctx context.Context)

// OnCredentialGone runs when an admin session or passkey is removed, so the
// chat layer can drop its push subscriptions and close live sockets.
var OnCredentialGone func(credentialID string)
