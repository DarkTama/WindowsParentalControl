package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

// ErrOffline is returned while no PC is connected.
var ErrOffline = errors.New("pc offline")

// Register mounts the tunnel endpoint and PC pairing routes and returns the
// TunnelAPI the other packages use. Task 3 fills it in; until then the PC is
// always offline.
func Register(mux *http.ServeMux, d app.Deps) app.TunnelAPI { return offline{} }

type offline struct{}

func (offline) Online() bool { return false }
func (offline) Forward(context.Context, app.Req) (app.Res, error) {
	return app.Res{}, ErrOffline
}
func (offline) Call(context.Context, string, any) (json.RawMessage, error) { return nil, ErrOffline }
func (offline) Notify(context.Context, string, any) error                  { return ErrOffline }
