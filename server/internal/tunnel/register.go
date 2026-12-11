package tunnel

import (
	"github.com/darktama/parentalcontrol/server/internal/app"
	"errors"
	"net/http"
)

// Errors returned by TunnelAPI methods.
var (
	ErrOffline  = errors.New("pc offline")
	ErrTimeout  = errors.New("pc timeout")
	ErrTooLarge = errors.New("body too large")
	ErrBadRes   = errors.New("bad response from pc")
)

// Register mounts the tunnel endpoint, the PC pairing routes and the proxy
// fallback ("/") on mux, and returns the TunnelAPI the other packages use.
func Register(mux *http.ServeMux, d app.Deps) app.TunnelAPI {
	s := newServer(d)
	s.mount(mux)
	OfflineHook = s.queue.offlineHook
	OnHello = s.queue.onHello
	OnAck = s.queue.onAck
	return s
}
