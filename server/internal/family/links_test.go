package family

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

type linkNotice struct {
	Op   string
	Args map[string]any
}

type linkFakeTunnel struct {
	mu      sync.Mutex
	online  bool
	failErr error
	notes   []linkNotice
}

func (f *linkFakeTunnel) Online() bool { return f.online }
func (f *linkFakeTunnel) Forward(context.Context, app.Req) (app.Res, error) {
	return app.Res{}, errors.New("offline")
}
func (f *linkFakeTunnel) Call(context.Context, string, any) (json.RawMessage, error) {
	return nil, errors.New("offline")
}
func (f *linkFakeTunnel) Notify(_ context.Context, op string, args any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return f.failErr
	}
	b, _ := json.Marshal(args)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	f.notes = append(f.notes, linkNotice{op, m})
	return nil
}

type linkFakePusher struct {
	mu   sync.Mutex
	sent []struct {
		personID int64
		msg      chat.PushMessage
	}
}

func (f *linkFakePusher) Notify(_ context.Context, personID int64, msg chat.PushMessage) {
	f.mu.Lock()
	f.sent = append(f.sent, struct {
		personID int64
		msg      chat.PushMessage
	}{personID, msg})
	f.mu.Unlock()
}

type linkRig struct {
	*rig
	tun    *linkFakeTunnel
	pusher *linkFakePusher
}

func newLinkRig(t *testing.T, online bool) *linkRig {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	r := &rig{t: t, db: db}
	r.now.Store(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC).Unix())
	tun := &linkFakeTunnel{online: online}
	if !online {
		tun.failErr = errors.New("pc offline")
	}
	pusher := &linkFakePusher{}
	r.d = app.Deps{
		Cfg: config.Config{Origin: testOrigin, Domain: "pc.test", DeviceIdleDays: 180},
		DB:  db, Tunnel: tun, Limits: app.DefaultLimits(),
		Now: func() time.Time { return time.Unix(r.now.Load(), 0) },
	}
	prevHello, prevDefault, prevEnrol, prevCredGone := tunnel.OnHello, devices.Default, auth.OnAdminEnrolled, auth.OnCredentialGone
	t.Cleanup(func() {
		tunnel.OnHello, devices.Default, auth.OnAdminEnrolled, auth.OnCredentialGone = prevHello, prevDefault, prevEnrol, prevCredGone
	})

	r.mux = http.NewServeMux()
	devices.Register(r.mux, r.d)
	r.core = chat.Register(r.mux, &chat.Env{DB: db, Now: r.d.Now, Pusher: pusher})
	Register(r.mux, r.d, r.core)
	return &linkRig{rig: r, tun: tun, pusher: pusher}
}

func (lr *linkRig) createToken(sid, name string) (tok, code string) {
	lr.t.Helper()
	args, _ := json.Marshal(map[string]any{"childSid": sid, "childName": name})
	h := devices.Default.Handlers()["link.create"]
	out, err := h(context.Background(), "pc1", args)
	if err != nil {
		lr.t.Fatalf("link.create: %v", err)
	}
	res := out.(devices.LinkCreateResult)
	_, tok, _ = strings.Cut(res.URL, "#")
	return tok, res.Code
}

func (lr *linkRig) redeem(credJSON, devName, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/vps/link/redeem", strings.NewReader(credJSON))
	req.Header.Set("Origin", testOrigin)
	req.RemoteAddr = ip + ":1234"
	w := httptest.NewRecorder()
	lr.mux.ServeHTTP(w, req)
	return w
}

func deviceCookieValue(w *httptest.ResponseRecorder) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == devices.CookieName {
			return c.Value
		}
	}
	return ""
}

func TestFirstPhoneLinksSecondIsPendingWithCard(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	tok1, _ := lr.createToken(sidA, "Ayu")
	w1 := lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Pertama"}`, tok1), "HP Pertama", "10.0.0.1")
	if w1.Code != 200 || !strings.Contains(w1.Body.String(), `"status":"active"`) {
		t.Fatalf("first redeem: %d %s", w1.Code, w1.Body)
	}
	if n := lr.count(`SELECT COUNT(*) FROM fam_card WHERE kind='link'`); n != 0 {
		t.Fatalf("first phone should not create link card, got %d", n)
	}

	tok2, _ := lr.createToken(sidA, "Ayu")
	w2 := lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Kedua"}`, tok2), "HP Kedua", "10.0.0.2")
	if w2.Code != 200 || !strings.Contains(w2.Body.String(), `"status":"pending"`) {
		t.Fatalf("second redeem: %d %s", w2.Code, w2.Body)
	}

	var cardID, msgID int64
	var state, payload string
	if err := lr.db.QueryRow(`SELECT id, msg_id, state, payload FROM fam_card WHERE kind='link'`).Scan(&cardID, &msgID, &state, &payload); err != nil {
		t.Fatalf("missing link card: %v", err)
	}
	if state != "pending" || !strings.Contains(payload, `"deviceName":"HP Kedua"`) || !strings.Contains(payload, `"oldDeviceName":"HP Pertama"`) {
		t.Fatalf("card state=%s payload=%s", state, payload)
	}

	// Admin receives urgent push and sees card in direct chat.
	if len(lr.pusher.sent) == 0 || !lr.pusher.sent[0].msg.Urgent {
		t.Fatalf("expected urgent push to admin, got %+v", lr.pusher.sent)
	}
	var directA int64
	lr.db.QueryRow(`SELECT conv_id FROM chat_msg WHERE id=?`, msgID).Scan(&directA)
	if w := lr.do(adm, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", directA), ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"kind":"card"`) {
		t.Fatalf("admin msgs: %d %s", w.Code, w.Body)
	}
}

func TestApproveActivatesNewAndRevokesOldInOneTransaction(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	tok1, _ := lr.createToken(sidA, "Ayu")
	c1 := deviceCookieValue(lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Lama"}`, tok1), "HP Lama", "10.0.0.1"))
	tok2, _ := lr.createToken(sidA, "Ayu")
	c2 := deviceCookieValue(lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Baru"}`, tok2), "HP Baru", "10.0.0.2"))

	var cardID int64
	lr.db.QueryRow(`SELECT id FROM fam_card WHERE kind='link'`).Scan(&cardID)

	// Fault injection between activating new and revoking old -> neither happens.
	devices.Default.BeforeApproveRevokeHook = func() error { return errors.New("injected fault") }
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", cardID), `{"action":"approve"}`); w.Code == 200 {
		t.Fatalf("expected failure on injected fault, got %d", w.Code)
	}
	devices.Default.BeforeApproveRevokeHook = nil

	if w := lr.do(cred{device: c1}, "GET", "/api/chat/me", ""); w.Code != 200 {
		t.Fatalf("old phone should still be active after rollback: %d", w.Code)
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("new phone should still be pending after rollback: %d", w.Code)
	}

	// Child cannot approve.
	if w := lr.do(cred{device: c1}, "POST", fmt.Sprintf("/api/fam/card/%d/decide", cardID), `{"action":"approve"}`); w.Code != 403 {
		t.Fatalf("child approve should be 403, got %d", w.Code)
	}

	// Real approve.
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", cardID), `{"action":"approve"}`); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/chat/me", ""); w.Code != 200 {
		t.Fatalf("new phone should authenticate: %d", w.Code)
	}
	if w := lr.do(cred{device: c1}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("old phone should be revoked: %d", w.Code)
	}
	var state string
	lr.db.QueryRow(`SELECT state FROM fam_card WHERE id=?`, cardID).Scan(&state)
	if state != "approved" {
		t.Fatalf("card state=%s", state)
	}
	if n := lr.count(`SELECT COUNT(*) FROM chat_msg WHERE kind='system'`); n != 1 {
		t.Fatalf("expected 1 system line, got %d", n)
	}
}

func TestRejectKeepsOldPhone(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	tok1, _ := lr.createToken(sidA, "Ayu")
	c1 := deviceCookieValue(lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Lama"}`, tok1), "HP Lama", "10.0.0.1"))
	tok2, _ := lr.createToken(sidA, "Ayu")
	c2 := deviceCookieValue(lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Baru"}`, tok2), "HP Baru", "10.0.0.2"))

	var cardID int64
	lr.db.QueryRow(`SELECT id FROM fam_card WHERE kind='link'`).Scan(&cardID)

	w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", cardID), `{"action":"reject","reason":"bukan HP kamu"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"declined"`) {
		t.Fatalf("reject: %d %s", w.Code, w.Body)
	}
	if w := lr.do(cred{device: c1}, "GET", "/api/chat/me", ""); w.Code != 200 {
		t.Fatalf("old phone must stay active: %d", w.Code)
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("rejected phone must not authenticate: %d", w.Code)
	}
	// Second decide is 409 already_resolved.
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", cardID), `{"action":"approve"}`); w.Code != 409 {
		t.Fatalf("second decide: %d", w.Code)
	}
}

func TestPendingNeverAuthenticatesAndExpiresAfterSevenDays(t *testing.T) {
	lr := newLinkRig(t, true)
	lr.admin()
	lr.children(sidA)
	lr.hello()

	tok1, _ := lr.createToken(sidA, "Ayu")
	lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Lama"}`, tok1), "HP Lama", "10.0.0.1")
	tok2, _ := lr.createToken(sidA, "Ayu")
	c2 := deviceCookieValue(lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Baru"}`, tok2), "HP Baru", "10.0.0.2"))

	if w := lr.do(cred{device: c2}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("pending on /api/chat/me: %d", w.Code)
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/vps/link/status", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Menunggu persetujuan") {
		t.Fatalf("link status: %d %s", w.Code, w.Body)
	}

	lr.now.Add(7*24*3600 + 1)
	n, err := devices.Default.SweepPending(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("SweepPending n=%d err=%v", n, err)
	}
	var state string
	lr.db.QueryRow(`SELECT state FROM fam_card WHERE kind='link'`).Scan(&state)
	if state != "expired" {
		t.Fatalf("card state=%s, want expired", state)
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/vps/link/status", ""); !strings.Contains(w.Body.String(), `"status":"unlinked"`) {
		t.Fatalf("expired link status: %s", w.Body)
	}
}

func TestApproveNotifiesPCBothWays(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	tok1, _ := lr.createToken(sidA, "Ayu")
	lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Lama"}`, tok1), "HP Lama", "10.0.0.1")
	tok2, _ := lr.createToken(sidA, "Ayu")
	lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Baru"}`, tok2), "HP Baru", "10.0.0.2")

	var oldID, newID string
	var cardID int64
	lr.db.QueryRow(`SELECT device_id FROM devices WHERE status='active'`).Scan(&oldID)
	lr.db.QueryRow(`SELECT device_id FROM devices WHERE status='pending'`).Scan(&newID)
	lr.db.QueryRow(`SELECT id FROM fam_card WHERE kind='link'`).Scan(&cardID)

	lr.tun.mu.Lock()
	lr.tun.notes = nil
	lr.tun.mu.Unlock()

	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", cardID), `{"action":"approve"}`); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	lr.tun.mu.Lock()
	var notes []linkNotice
	for _, n := range lr.tun.notes {
		if n.Op != "fam.unread" { // the unread count is the family adapter talking, not the link flow
			notes = append(notes, n)
		}
	}
	lr.tun.mu.Unlock()
	if len(notes) != 2 || notes[0].Op != "device.linked" || notes[0].Args["deviceId"] != newID || notes[0].Args["pending"] != false ||
		notes[1].Op != "device.revoked" || notes[1].Args["deviceId"] != oldID {
		t.Fatalf("unexpected tunnel notes: %+v", notes)
	}
}

func TestApproveWorksWithPCOffline(t *testing.T) {
	lr := newLinkRig(t, false)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	tok1, _ := lr.createToken(sidA, "Ayu")
	lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Lama"}`, tok1), "HP Lama", "10.0.0.1")
	tok2, _ := lr.createToken(sidA, "Ayu")
	c2 := deviceCookieValue(lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Baru"}`, tok2), "HP Baru", "10.0.0.2"))

	var cardID int64
	lr.db.QueryRow(`SELECT id FROM fam_card WHERE kind='link'`).Scan(&cardID)
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", cardID), `{"action":"approve"}`); w.Code != 200 {
		t.Fatalf("approve offline: %d %s", w.Code, w.Body)
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/chat/me", ""); w.Code != 200 {
		t.Fatalf("new phone should work offline: %d", w.Code)
	}
}

func TestAdminCreateLinkForLoggedOffChild(t *testing.T) {
	lr := newLinkRig(t, false)
	adm := cred{admin: lr.admin()}
	lr.children(sidA, sidB)
	lr.hello()
	devB := cred{device: lr.device("dev-b", sidB, KindPhone, "active", nil)}

	// Child session -> 403.
	if w := lr.do(devB, "POST", "/api/vps/link/admin-create", fmt.Sprintf(`{"childSid":%q}`, sidA)); w.Code != 403 {
		t.Fatalf("child admin-create: %d %s", w.Code, w.Body)
	}

	// Admin creates link for logged-off child A with PC offline.
	w := lr.do(adm, "POST", "/api/vps/link/admin-create", fmt.Sprintf(`{"childSid":%q}`, sidA))
	if w.Code != 200 {
		t.Fatalf("admin-create: %d %s", w.Code, w.Body)
	}
	var res devices.LinkCreateResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.URL, testOrigin+"/link#") || len(res.Code) != 6 {
		t.Fatalf("bad result: %+v", res)
	}
	if res.ExpiresAt != lr.now.Load()+600 {
		t.Fatalf("expiresAt=%d want %d", res.ExpiresAt, lr.now.Load()+600)
	}
	// Never put in chat.
	if n := lr.count(`SELECT COUNT(*) FROM chat_msg`); n != 0 {
		t.Fatalf("admin-create must not post to chat: %d messages", n)
	}

	// Child redeems with code after 5 minutes (within 10 min window).
	lr.now.Add(5 * 60)
	wRedeem := lr.redeem(fmt.Sprintf(`{"code":%q,"deviceName":"HP Ayu"}`, res.Code), "HP Ayu", "10.0.0.5")
	if wRedeem.Code != 200 {
		t.Fatalf("redeem admin link at 5m: %d %s", wRedeem.Code, wRedeem.Body)
	}

	// Fresh admin link expires after 10 minutes.
	w2 := lr.do(adm, "POST", "/api/vps/link/admin-create", fmt.Sprintf(`{"childSid":%q}`, sidA))
	var res2 devices.LinkCreateResult
	json.Unmarshal(w2.Body.Bytes(), &res2)
	lr.now.Add(10*60 + 1)
	if wExp := lr.redeem(fmt.Sprintf(`{"code":%q,"deviceName":"Late"}`, res2.Code), "Late", "10.0.0.6"); wExp.Code != 400 {
		t.Fatalf("expired admin link: %d %s", wExp.Code, wExp.Body)
	}

	// Counts toward 5 per hour limit.
	lr.now.Add(3600)
	for i := 0; i < 5; i++ {
		if wi := lr.do(adm, "POST", "/api/vps/link/admin-create", fmt.Sprintf(`{"childSid":%q}`, sidA)); wi.Code != 200 {
			t.Fatalf("link %d: %d %s", i, wi.Code, wi.Body)
		}
	}
	if w6 := lr.do(adm, "POST", "/api/vps/link/admin-create", fmt.Sprintf(`{"childSid":%q}`, sidA)); w6.Code != 429 {
		t.Fatalf("6th link in hour: %d %s", w6.Code, w6.Body)
	}
}

func TestRevokeClosesPushAndSockets(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	var gone []string
	lr.core.Env().OnCredentialGone = append(lr.core.Env().OnCredentialGone, func(id string) {
		gone = append(gone, id)
	})

	tok1, _ := lr.createToken(sidA, "Ayu")
	lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Ayu"}`, tok1), "HP Ayu", "10.0.0.1")
	var devID string
	lr.db.QueryRow(`SELECT device_id FROM devices WHERE status='active'`).Scan(&devID)
	childPID := lr.person(RoleChild, sidA)
	adminPID := lr.person(RoleAdmin, "")

	// Seed push subscriptions for device, admin session 1, and admin session 2.
	lr.exec(`INSERT INTO chat_push(person_id, credential_id, endpoint, p256dh, auth, created_at) VALUES(?,?,?,?,?,?)`,
		childPID, devID, "https://push.test/child", "k", "a", lr.now.Load())
	adminSessHash := store.Hash(adm.admin)
	lr.exec(`INSERT INTO chat_push(person_id, credential_id, endpoint, p256dh, auth, created_at) VALUES(?,?,?,?,?,?)`,
		adminPID, adminSessHash, "https://push.test/admin1", "k", "a", lr.now.Load())

	// 1) Revoking the device deletes its push subscription and fires OnCredentialGone.
	if err := devices.Default.Revoke(context.Background(), devID); err != nil {
		t.Fatal(err)
	}
	if n := lr.count(`SELECT COUNT(*) FROM chat_push WHERE credential_id=?`, devID); n != 0 {
		t.Fatalf("child push subscription still present")
	}
	if len(gone) != 1 || gone[0] != devID {
		t.Fatalf("gone after device revoke = %v", gone)
	}

	// 2) Admin logout deletes that admin session's push subscription.
	auth.Register(lr.mux, lr.d)
	req := httptest.NewRequest("POST", "/auth/logout", nil)
	req.Header.Set("Origin", testOrigin)
	req.AddCookie(&http.Cookie{Name: auth.AdminCookie, Value: adm.admin})
	w := httptest.NewRecorder()
	lr.mux.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("logout: %d %s", w.Code, w.Body)
	}
	if n := lr.count(`SELECT COUNT(*) FROM chat_push WHERE credential_id=?`, adminSessHash); n != 0 {
		t.Fatalf("admin push subscription survived logout")
	}
	if len(gone) != 2 || gone[1] != adminSessHash {
		t.Fatalf("gone after logout = %v", gone)
	}

	// 3) RevokeAllSessions and RemovePasskey drop remaining admin session subscriptions.
	tokA := "admin-sess-a"
	hashA := store.Hash(tokA)
	lr.exec(`INSERT INTO admin_sessions(token_hash, created_at, expires_at) VALUES(?,?,?)`, hashA, lr.now.Load(), lr.now.Load()+3600)
	lr.exec(`INSERT INTO chat_push(person_id, credential_id, endpoint, p256dh, auth, created_at) VALUES(?,?,?,?,?,?)`,
		adminPID, hashA, "https://push.test/adminA", "k", "a", lr.now.Load())
	if _, err := auth.RevokeAllSessions(context.Background(), lr.d); err != nil {
		t.Fatal(err)
	}
	if n := lr.count(`SELECT COUNT(*) FROM chat_push WHERE credential_id=?`, hashA); n != 0 {
		t.Fatalf("admin push subscription survived RevokeAllSessions")
	}

	// 4) RemovePasskey drops all admin session subscriptions.
	lr.exec(`INSERT INTO passkeys(credential_id, name, credential, created_at) VALUES(x'01','k1',x'01',1),(x'02','k2',x'02',1)`)
	tokB := "admin-sess-b"
	hashB := store.Hash(tokB)
	lr.exec(`INSERT INTO admin_sessions(token_hash, created_at, expires_at) VALUES(?,?,?)`, hashB, lr.now.Load(), lr.now.Load()+3600)
	lr.exec(`INSERT INTO chat_push(person_id, credential_id, endpoint, p256dh, auth, created_at) VALUES(?,?,?,?,?,?)`,
		adminPID, hashB, "https://push.test/adminB", "k", "a", lr.now.Load())
	if err := auth.RemovePasskey(context.Background(), lr.d, base64.RawURLEncoding.EncodeToString([]byte{1})); err != nil {
		t.Fatalf("RemovePasskey: %v", err)
	}
	if n := lr.count(`SELECT COUNT(*) FROM chat_push WHERE credential_id=?`, hashB); n != 0 {
		t.Fatalf("admin push subscription survived RemovePasskey")
	}
}
