package family

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/devices"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

type fakePusher struct {
	mu   sync.Mutex
	sent []struct {
		personID int64
		msg      chat.PushMessage
	}
}

func (f *fakePusher) Notify(_ context.Context, personID int64, m chat.PushMessage) {
	f.mu.Lock()
	f.sent = append(f.sent, struct {
		personID int64
		msg      chat.PushMessage
	}{personID, m})
	f.mu.Unlock()
}

func (f *fakePusher) countFor(personID int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, s := range f.sent {
		if s.personID == personID {
			n++
		}
	}
	return n
}

type fakeHub struct {
	mu    sync.Mutex
	convs []struct {
		convID int64
		frame  any
	}
	people []struct {
		personID int64
		frame    any
	}
}

func (h *fakeHub) Broadcast(convID int64, frame any) {
	h.mu.Lock()
	h.convs = append(h.convs, struct {
		convID int64
		frame  any
	}{convID, frame})
	h.mu.Unlock()
}

func (h *fakeHub) ToPerson(personID int64, frame any) {
	h.mu.Lock()
	h.people = append(h.people, struct {
		personID int64
		frame    any
	}{personID, frame})
	h.mu.Unlock()
}

func (h *fakeHub) personFrames(personID int64) []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []any
	for _, p := range h.people {
		if p.personID == personID {
			out = append(out, p.frame)
		}
	}
	return out
}

func (h *fakeHub) cardFrames() []CardFrame {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []CardFrame
	for _, c := range h.convs {
		if cf, ok := c.frame.(CardFrame); ok {
			out = append(out, cf)
		}
	}
	return out
}

type fakeTunnel struct {
	mu        sync.Mutex
	online    atomic.Bool
	forwardFn func(ctx context.Context, r app.Req) (app.Res, error)
	enqueueFn func(ctx context.Context, childSid, kind string, payload json.RawMessage) (int64, error)
	reqs      []app.Req
	notifies  []struct {
		op   string
		args any
	}
	notifyCh chan UnreadArgs
}

func newFakeTunnel() *fakeTunnel {
	ft := &fakeTunnel{notifyCh: make(chan UnreadArgs, 32)}
	ft.online.Store(true)
	return ft
}

func (f *fakeTunnel) Online() bool { return f.online.Load() }

func (f *fakeTunnel) Forward(ctx context.Context, r app.Req) (app.Res, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	fn := f.forwardFn
	f.mu.Unlock()
	if !f.Online() {
		return app.Res{}, tunnel.ErrOffline
	}
	if fn != nil {
		return fn(ctx, r)
	}
	return app.Res{Status: 200, Body: []byte(`{"success":true}`)}, nil
}

func (f *fakeTunnel) Call(context.Context, string, any) (json.RawMessage, error) {
	return nil, errors.New("unused")
}

func (f *fakeTunnel) Notify(_ context.Context, op string, args any) error {
	if !f.Online() {
		return tunnel.ErrOffline
	}
	f.mu.Lock()
	f.notifies = append(f.notifies, struct {
		op   string
		args any
	}{op, args})
	f.mu.Unlock()
	if u, ok := args.(UnreadArgs); ok {
		select {
		case f.notifyCh <- u:
		default:
		}
	}
	return nil
}

func (f *fakeTunnel) Enqueue(ctx context.Context, childSid, kind string, payload json.RawMessage) (int64, error) {
	f.mu.Lock()
	fn := f.enqueueFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, childSid, kind, payload)
	}
	return 0, errors.New("no queue")
}

func (f *fakeTunnel) forwarded() []app.Req {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]app.Req(nil), f.reqs...)
}

type famRig struct {
	*rig
	tun    *fakeTunnel
	hub    *fakeHub
	pusher *fakePusher
	svc    *familyService
}

func newFamRig(t *testing.T) *famRig {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	r := &rig{t: t, db: db}
	r.now.Store(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC).Unix())
	tun := newFakeTunnel()
	loc := time.FixedZone("WIB", 7*3600)
	r.d = app.Deps{
		Cfg:    config.Config{Origin: testOrigin, DeviceIdleDays: 180, Location: loc},
		DB:     db,
		Limits: app.DefaultLimits(),
		Now:    func() time.Time { return time.Unix(r.now.Load(), 0) },
		Tunnel: tun,
	}
	prevHello, prevAck, prevDefault, prevEnrol := tunnel.OnHello, tunnel.OnAck, devices.Default, auth.OnAdminEnrolled
	t.Cleanup(func() {
		tunnel.OnHello, tunnel.OnAck, devices.Default, auth.OnAdminEnrolled = prevHello, prevAck, prevDefault, prevEnrol
	})
	devices.Default = devices.New(r.d)
	r.mux = http.NewServeMux()
	pusher := &fakePusher{}
	r.core = chat.Register(r.mux, &chat.Env{DB: db, Now: r.d.Now, Pusher: pusher})

	env := r.core.Env()
	pol := NewFamilyPolicy(db, env.Limits.DeleteWindow)
	env.Policy = pol
	env.Authenticate = newIdentity(r.d, r.core).authenticate
	env.CheckOrigin = func(req *http.Request) bool { return auth.CheckOrigin(r.d.Cfg, req) }

	p := &persons{db: db, core: r.core, policy: pol, now: r.d.Now}
	auth.OnAdminEnrolled = p.onAdminEnrolled
	chainHello(p.onHello)
	p.syncAll(context.Background())

	svc := newFamilyService(r.d, r.core, p)
	hub := &fakeHub{}
	svc.setHub(hub)
	svc.mount(r.mux)

	return &famRig{rig: r, tun: tun, hub: hub, pusher: pusher, svc: svc}
}

func readyFam(t *testing.T) (*famRig, cred, cred, cred) {
	fr := newFamRig(t)
	adm := cred{admin: fr.admin()}
	fr.children(sidA, sidB)
	fr.hello()
	a := cred{device: fr.device("dev-a", sidA, KindPhone, "active", nil)}
	b := cred{device: fr.device("dev-b", sidB, KindPhone, "active", nil)}
	return fr, adm, a, b
}

func TestUpsertCreatesCardMessageOnceAndPushesAdmin(t *testing.T) {
	fr, adm, a, _ := readyFam(t)
	args := CardUpsertArgs{
		RefKind:  "grace",
		RefID:    "req-42",
		ChildSid: sidA,
		Kind:     "extra_time",
		State:    "pending",
		Payload:  map[string]any{"minutes": 30, "reason": "PR sekolah"},
	}
	v1, err := fr.svc.upsertCard(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	if v1.CardID <= 0 || v1.State != "pending" {
		t.Fatalf("unexpected view: %+v", v1)
	}
	// Repeat upsert with identical args: no duplicate card, no duplicate message, no extra push.
	adminID := fr.person(RoleAdmin, "")
	pushesAfterFirst := fr.pusher.countFor(adminID)
	if pushesAfterFirst != 1 {
		t.Fatalf("expected 1 push to admin, got %d", pushesAfterFirst)
	}
	v2, err := fr.svc.upsertCard(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	if v2.CardID != v1.CardID {
		t.Fatalf("card duplicated: %d vs %d", v1.CardID, v2.CardID)
	}
	if n := fr.count(`SELECT COUNT(*) FROM fam_card`); n != 1 {
		t.Fatalf("expected 1 fam_card row, got %d", n)
	}
	if n := fr.count(`SELECT COUNT(*) FROM chat_msg WHERE kind='card'`); n != 1 {
		t.Fatalf("expected 1 card msg, got %d", n)
	}
	if got := fr.pusher.countFor(adminID); got != pushesAfterFirst {
		t.Fatalf("repeat upsert pushed again: %d -> %d", pushesAfterFirst, got)
	}
	// Card message appears in child A's direct conversation with admin.
	var directA int64
	fr.db.QueryRow(`SELECT conv_id FROM chat_member WHERE person_id=? AND conv_id IN (SELECT id FROM chat_conv WHERE kind='direct')`, fr.person(RoleChild, sidA)).Scan(&directA)
	if w := fr.do(a, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", directA), ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"kind":"card"`) || !strings.Contains(w.Body.String(), fmt.Sprintf(`"cardId":%d`, v1.CardID)) {
		t.Fatalf("child cannot read card msg: %d %s", w.Code, w.Body)
	}
	if w := fr.do(adm, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", directA), ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"PR sekolah"`) {
		t.Fatalf("admin cannot read card msg: %d %s", w.Code, w.Body)
	}
}

func TestUpsertNeverMovesFinalStateBackToPending(t *testing.T) {
	fr, _, _, _ := readyFam(t)
	_, err := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-10", ChildSid: sidA, Kind: "extra_time", State: "approved",
		Payload: map[string]any{"minutes": 15, "reason": "ok", "decidedMinutes": 15},
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-10", ChildSid: sidA, Kind: "extra_time", State: "pending",
		Payload: map[string]any{"minutes": 15, "reason": "ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.State != "approved" {
		t.Fatalf("final state moved back to %q", v.State)
	}
	var dbState string
	fr.db.QueryRow(`SELECT state FROM fam_card WHERE ref_kind='grace' AND ref_id='req-10'`).Scan(&dbState)
	if dbState != "approved" {
		t.Fatalf("db state moved to %q", dbState)
	}
}

func TestUpsertAcceptsDotNetPayloads(t *testing.T) {
	fr, adm, a, _ := readyFam(t)

	snapRaw, err := os.ReadFile(filepath.Join("testdata", "rpc", "fam.snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fr.svc.handleSnapshotOp(context.Background(), "pc1", snapRaw); err != nil {
		t.Fatalf("fam.snapshot fixture rejected: %v", err)
	}
	if w := fr.do(adm, "GET", "/api/fam/snapshot", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"S-1-5-21-1-2-3-1001"`) {
		t.Fatalf("snapshot read failed: %d %s", w.Code, w.Body)
	}

	cardRaw, err := os.ReadFile(filepath.Join("testdata", "rpc", "fam.card.upsert.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fr.svc.handleCardUpsertOp(context.Background(), "pc1", cardRaw); err != nil {
		t.Fatalf("fam.card.upsert fixture rejected: %v", err)
	}
	// Also test a .NET ChatBridge payload where optional fields are omitted and queueSeq is absent.
	dotNetGrace := []byte(`{"refKind":"grace","refId":"req-99","childSid":"` + sidA + `","kind":"schedule","state":"pending","payload":{"minutes":90,"reason":"les","targetDate":"2026-12-20","start":"09:00","end":"18:00"}}`)
	if _, err := fr.svc.handleCardUpsertOp(context.Background(), "pc1", dotNetGrace); err != nil {
		t.Fatalf("dotNetGrace rejected: %v", err)
	}
	dotNetTurn := []byte(`{"refKind":"turn","refId":"turn-5","childSid":"` + sidA + `","kind":"turn","state":"pending","payload":{"requester":"Ayu","holder":"Budi","escalationReason":"refused"}}`)
	if _, err := fr.svc.handleCardUpsertOp(context.Background(), "pc1", dotNetTurn); err != nil {
		t.Fatalf("dotNetTurn rejected: %v", err)
	}
	if len(fr.hub.cardFrames()) < 3 {
		t.Fatalf("expected hub card frames for upserts, got %d", len(fr.hub.cardFrames()))
	}
	_ = a
}

func TestOnPurgeCleansFinalizedCardsAndOldDedupe(t *testing.T) {
	fr, _, _, _ := readyFam(t)
	cFinal, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-p1", ChildSid: sidA, Kind: "extra_time", State: "approved",
		Payload: map[string]any{"minutes": 15, "reason": "ok"},
	})
	cOpen, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-p2", ChildSid: sidA, Kind: "extra_time", State: "pending",
		Payload: map[string]any{"minutes": 15, "reason": "ok"},
	})
	var msgFinal, msgOpen int64
	fr.db.QueryRow(`SELECT msg_id FROM fam_card WHERE id=?`, cFinal.CardID).Scan(&msgFinal)
	fr.db.QueryRow(`SELECT msg_id FROM fam_card WHERE id=?`, cOpen.CardID).Scan(&msgOpen)

	oldTS := fr.now.Load() - int64((49 * time.Hour).Seconds())
	freshTS := fr.now.Load() - int64((1 * time.Hour).Seconds())
	fr.exec(`INSERT INTO fam_ask_dedupe(person_id, client_id, status, response, created_at) VALUES(1,'old',200,'{}',?)`, oldTS)
	fr.exec(`INSERT INTO fam_ask_dedupe(person_id, client_id, status, response, created_at) VALUES(1,'new',200,'{}',?)`, freshTS)

	fr.svc.onPurge([]int64{msgFinal, msgOpen})

	if n := fr.count(`SELECT COUNT(*) FROM fam_card WHERE id=?`, cFinal.CardID); n != 0 {
		t.Fatal("finalized purged card should be deleted")
	}
	if n := fr.count(`SELECT COUNT(*) FROM fam_card WHERE id=?`, cOpen.CardID); n != 1 {
		t.Fatal("pending card must not be deleted by purge")
	}
	if n := fr.count(`SELECT COUNT(*) FROM fam_ask_dedupe WHERE client_id='old'`); n != 0 {
		t.Fatal("old dedupe row should be purged")
	}
	if n := fr.count(`SELECT COUNT(*) FROM fam_ask_dedupe WHERE client_id='new'`); n != 1 {
		t.Fatal("fresh dedupe row should remain")
	}
}

func TestDecideOnlyForAdmin(t *testing.T) {
	fr, _, a, _ := readyFam(t)
	v, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-11", ChildSid: sidA, Kind: "extra_time", State: "pending",
		Payload: map[string]any{"minutes": 30, "reason": "tugas"},
	})
	w := fr.do(a, "POST", fmt.Sprintf("/api/fam/card/%d/decide", v.CardID), `{"action":"approve"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("child decided card: %d %s", w.Code, w.Body)
	}
	if len(fr.tun.forwarded()) != 0 {
		t.Fatal("child request should not reach PC")
	}
}

func TestDecideApprovePartialDeclineMapToResolveRequest(t *testing.T) {
	fr, adm, _, _ := readyFam(t)
	var seen []map[string]any
	fr.tun.forwardFn = func(_ context.Context, r app.Req) (app.Res, error) {
		var body map[string]any
		json.Unmarshal(r.Body, &body)
		body["_path"] = r.Path
		seen = append(seen, body)
		return app.Res{Status: 200, Body: []byte(`{"success":true}`)}, nil
	}

	c1, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-1", ChildSid: sidA, Kind: "extra_time", State: "pending",
		Payload: map[string]any{"minutes": 30, "reason": "belajar"},
	})
	if w := fr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", c1.CardID), `{"action":"approve"}`); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}

	c2, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-2", ChildSid: sidA, Kind: "schedule", State: "pending",
		Payload: map[string]any{"minutes": 120, "reason": "libur", "targetDate": "2026-12-20", "start": "08:00", "end": "20:00"},
	})
	w := fr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", c2.CardID), `{"action":"partial","minutes":90,"start":"09:00","end":"18:00"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"partial"`) {
		t.Fatalf("partial schedule: %d %s", w.Code, w.Body)
	}

	c3, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-3", ChildSid: sidA, Kind: "extra_time", State: "pending",
		Payload: map[string]any{"minutes": 20, "reason": "main"},
	})
	if w := fr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", c3.CardID), `{"action":"decline","reason":"Sudah malam"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"declined"`) {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}

	c4, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "turn", RefID: "turn-4", ChildSid: sidA, Kind: "turn", State: "pending",
		Payload: map[string]any{"requester": "Ayu", "holder": "Budi"},
	})
	if w := fr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", c4.CardID), `{"action":"approve"}`); w.Code != 200 {
		t.Fatalf("turn approve: %d %s", w.Code, w.Body)
	}

	if len(seen) != 4 {
		t.Fatalf("expected 4 PC forwards, got %d", len(seen))
	}
	if seen[0]["_path"] != "/api/admin/resolve-request" || seen[0]["action"] != "approve" || int(seen[0]["minutes"].(float64)) != 30 {
		t.Fatalf("approve mismatch: %+v", seen[0])
	}
	if seen[1]["_path"] != "/api/admin/resolve-request" || seen[1]["action"] != "approve" || int(seen[1]["minutes"].(float64)) != 90 || seen[1]["start"] != "09:00" || seen[1]["end"] != "18:00" {
		t.Fatalf("partial schedule mismatch: %+v", seen[1])
	}
	if seen[2]["_path"] != "/api/admin/resolve-request" || seen[2]["action"] != "decline" || seen[2]["reason"] != "Sudah malam" {
		t.Fatalf("decline mismatch: %+v", seen[2])
	}
	if seen[3]["_path"] != "/api/admin/turn/resolve" || int(seen[3]["requestId"].(float64)) != 4 || seen[3]["action"] != "approve" {
		t.Fatalf("turn mismatch: %+v", seen[3])
	}
}

func TestDecideAlreadyResolvedShowsTrueState(t *testing.T) {
	fr, adm, _, _ := readyFam(t)
	c, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-77", ChildSid: sidA, Kind: "extra_time", State: "pending",
		Payload: map[string]any{"minutes": 30, "reason": "belajar"},
	})
	fr.tun.forwardFn = func(_ context.Context, _ app.Req) (app.Res, error) {
		return app.Res{Status: http.StatusConflict, Body: []byte(`{"error":"Request already decided","status":"DECLINED"}`)}, nil
	}
	w := fr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", c.CardID), `{"action":"approve"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"state":"declined"`) {
		t.Fatalf("expected true state declined in response: %s", w.Body)
	}
	var dbState string
	fr.db.QueryRow(`SELECT state FROM fam_card WHERE id=?`, c.CardID).Scan(&dbState)
	if dbState != "declined" {
		t.Fatalf("db state not updated to declined: %q", dbState)
	}
}

func TestDecideWhilePCOffIsRefusedAndCardUnchanged(t *testing.T) {
	fr, adm, _, _ := readyFam(t)
	c, _ := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "req-88", ChildSid: sidA, Kind: "extra_time", State: "pending",
		Payload: map[string]any{"minutes": 30, "reason": "belajar"},
	})
	fr.tun.online.Store(false)
	w := fr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", c.CardID), `{"action":"approve"}`)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"pc_offline"`) {
		t.Fatalf("expected 503 pc_offline, got %d %s", w.Code, w.Body)
	}
	var dbState string
	fr.db.QueryRow(`SELECT state FROM fam_card WHERE id=?`, c.CardID).Scan(&dbState)
	if dbState != "pending" {
		t.Fatalf("card state changed while PC off: %q", dbState)
	}
}
