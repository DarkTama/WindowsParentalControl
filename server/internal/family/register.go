package family

import (
	"context"
	"net/http"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

// AppName and AppIconFile are placeholders (owner decision 40 is open): the
// working name and the current icon. Everything user-visible that needs the
// product name reads it from here or from the i18n files; replace both in one
// step when the owner decides.
const (
	AppName     = "Keluarga"
	AppIconFile = "icon.ico"
)

// Register wires the parental layer onto the chat core: identity (admin
// session or device cookie), the admin-reads-all policy, and persons and
// conversations kept in step with the PC's children. Later tasks add the
// cards, the snapshot and the routes here.
//
// The core is built first with a default policy and no identity; the adapter
// then fills those two fields of its Env, which the core reads on every call.
func Register(mux *http.ServeMux, d app.Deps, core *chat.Core) {
	if d.DB == nil {
		return // a handler built without a database (a smoke test) has no chat to wire
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	LoadLanguage(d.DB)
	env := core.Env()
	pol := NewFamilyPolicy(d.DB, env.Limits.DeleteWindow)
	env.Policy = pol
	env.Authenticate = newIdentity(d, core).authenticate
	env.Disabled = func() bool { return !ChatEnabled(d.DB) }
	env.CheckOrigin = func(r *http.Request) bool { return auth.CheckOrigin(d.Cfg, r) }

	p := &persons{db: d.DB, core: core, policy: pol, now: d.Now}
	auth.OnAdminEnrolled = p.onAdminEnrolled
	chainHello(p.onHello)
	// Backfill covers an install that already has an admin and children; this
	// just makes sure the policy knows the admin and nothing is missing.
	p.syncAll(context.Background())
	registerRetention(d, core)
	ls := registerLinks(mux, d, core)
	registerPCSession(mux, d)
	registerPIN(mux, d, core)

	svc := newFamilyService(d, core, p)
	svc.linkHTTP = ls.decideLinkCardHTTP
	hub := core.Hub()
	svc.setHub(hub)
	onChatOff = func() { go hub.Close() } // open sockets go now; the refusal keeps them out
	hub.SetReadyMeta(func(chat.Principal) map[string]any {
		return map[string]any{"pcOnline": svc.pcOnline(), "adminName": AdminName(d.DB)}
	})
	chainGone(func(string) { svc.BroadcastSnapshot(context.Background(), false) })
	svc.mount(mux)
	registerWeb(mux)
	tunnel.ChatEnabled = func() bool { return ChatEnabled(d.DB) }
}

// chainGone adds fn after whatever disconnect hook the tunnel already has.
func chainGone(fn func(pcID string)) {
	prev := tunnel.OnGone
	tunnel.OnGone = func(pcID string) {
		if prev != nil {
			prev(pcID)
		}
		fn(pcID)
	}
}

func (f *familyService) mount(mux *http.ServeMux) {
	if mux != nil {
		mux.HandleFunc("GET /api/fam/snapshot", f.handleGetSnapshot)
		mux.HandleFunc("POST /api/fam/ask", f.handleAsk)
		mux.HandleFunc("POST /api/fam/card/{id}/decide", f.handleDecide)
		mux.HandleFunc("POST /api/fam/actions", f.handleActions)
		mux.HandleFunc("GET /api/fam/settings", f.handleGetSettings)
		mux.HandleFunc("POST /api/fam/settings", f.handleSetSettings)
	}
	tunnel.RegisterOp("fam.snapshot", f.handleSnapshotOp)
	tunnel.RegisterOp("fam.card.upsert", f.handleCardUpsertOp)
	tunnel.RegisterOp("fam.settings.set", f.handleSettingsOp)
	chainAck(f.onAck)
	env := f.core.Env()
	env.OnMessage = append(env.OnMessage, f.onMessage)
	env.OnRead = append(env.OnRead, f.onRead)
	env.OnPurge = append(env.OnPurge, f.onPurge)
}

func chainAck(fn func(context.Context, string, tunnel.Ack)) {
	prev := tunnel.OnAck
	tunnel.OnAck = func(ctx context.Context, pcID string, a tunnel.Ack) {
		if prev != nil {
			prev(ctx, pcID, a)
		}
		fn(ctx, pcID, a)
	}
}
