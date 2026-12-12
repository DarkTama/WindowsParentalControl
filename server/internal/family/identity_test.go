package family

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

const (
	testOrigin = "https://pc.test"
	sidA       = "S-1-5-21-1-2-3-1001"
	sidB       = "S-1-5-21-1-2-3-1002"
)

type rig struct {
	t    *testing.T
	db   *store.DB
	core *chat.Core
	mux  *http.ServeMux
	now  atomic.Int64
	d    app.Deps
}

// newRig builds the real wiring: the chat core, the devices service for the
// device cookie, auth.Identify for the admin session, and the family adapter.
func newRig(t *testing.T) *rig {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := &rig{t: t, db: db}
	r.now.Store(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC).Unix())
	r.d = app.Deps{
		Cfg: config.Config{Origin: testOrigin, DeviceIdleDays: 180}, DB: db, Log: nil,
		Limits: app.DefaultLimits(), Now: func() time.Time { return time.Unix(r.now.Load(), 0) },
	}
	prevHello, prevDefault, prevEnrol, prevCredGone := tunnel.OnHello, devices.Default, auth.OnAdminEnrolled, auth.OnCredentialGone
	t.Cleanup(func() {
		tunnel.OnHello, devices.Default, auth.OnAdminEnrolled, auth.OnCredentialGone = prevHello, prevDefault, prevEnrol, prevCredGone
	})
	devices.Default = devices.New(r.d)
	r.mux = http.NewServeMux()
	r.core = chat.Register(r.mux, &chat.Env{DB: db, Now: r.d.Now})
	Register(r.mux, r.d, r.core)
	return r
}

func (r *rig) exec(q string, args ...any) {
	r.t.Helper()
	if _, err := r.db.Exec(q, args...); err != nil {
		r.t.Fatalf("%s: %v", q, err)
	}
}

// admin creates the admin account and returns the session cookie value.
func (r *rig) admin() string {
	r.exec(`INSERT OR IGNORE INTO admin_user(id, user_handle, created_at) VALUES(1, x'01', 1)`)
	tok := "admin-session-secret"
	r.exec(`INSERT INTO admin_sessions(token_hash, created_at, expires_at) VALUES(?,?,?)`, store.Hash(tok), r.now.Load(), r.now.Load()+24*3600)
	return tok
}

func (r *rig) children(sids ...string) {
	r.exec(`DELETE FROM children`)
	names := map[string]string{sidA: "Ayu", sidB: "Budi"}
	for _, s := range sids {
		r.exec(`INSERT INTO children(pc_id, sid, name) VALUES('pc1',?,?)`, s, names[s])
	}
}

func (r *rig) hello() {
	tunnel.OnHello(context.Background(), "pc1", func(any) error { return nil })
}

// device inserts a device row and returns its cookie value.
func (r *rig) device(id, sid, kind, status string, expires any) string {
	cookie := "cookie-" + id
	r.exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, kind, expires_at, person_id)
		VALUES(?,?,?,?,?,?,?,?,?,(SELECT id FROM chat_person WHERE role='child' AND ref=?))`,
		id, "pc1", sid, store.Hash(cookie), id, status, r.now.Load(), kind, expires, sid)
	return cookie
}

type cred struct{ admin, device string }

func (r *rig) do(c cred, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if c.admin != "" {
		req.AddCookie(&http.Cookie{Name: auth.AdminCookie, Value: c.admin})
	}
	if c.device != "" {
		req.AddCookie(&http.Cookie{Name: devices.CookieName, Value: c.device})
	}
	if method != "GET" {
		req.Header.Set("Origin", testOrigin)
	}
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req)
	return w
}

func (r *rig) person(role, ref string) int64 {
	r.t.Helper()
	var id int64
	q := `SELECT id FROM chat_person WHERE role=? AND ref=?`
	if ref == "" {
		q = `SELECT id FROM chat_person WHERE role=? AND ref IS NULL`
	}
	var err error
	if ref == "" {
		err = r.db.QueryRow(q, role).Scan(&id)
	} else {
		err = r.db.QueryRow(q, role, ref).Scan(&id)
	}
	if err != nil {
		r.t.Fatalf("person %s %s: %v", role, ref, err)
	}
	return id
}

func (r *rig) count(q string, args ...any) int {
	var n int
	if err := r.db.QueryRow(q, args...).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// ready: admin, two children, hello done, one active phone each.
func ready(t *testing.T) (*rig, cred, cred, cred) {
	r := newRig(t)
	adm := cred{admin: r.admin()}
	r.children(sidA, sidB)
	r.hello()
	a := cred{device: r.device("dev-a", sidA, KindPhone, "active", nil)}
	b := cred{device: r.device("dev-b", sidB, KindPhone, "active", nil)}
	return r, adm, a, b
}

func TestHelloCreatesPersonsAndConversations(t *testing.T) {
	r := newRig(t)
	r.admin()
	r.children(sidA, sidB)
	r.hello()
	if n := r.count(`SELECT COUNT(*) FROM chat_person WHERE role='child' AND disabled_at IS NULL`); n != 2 {
		t.Fatalf("%d child persons", n)
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_conv WHERE kind='direct'`); n != 2 {
		t.Fatalf("%d direct chats", n)
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_conv WHERE key='family'`); n != 1 {
		t.Fatalf("%d groups", n)
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_member m JOIN chat_conv c ON c.id=m.conv_id WHERE c.key='family' AND m.mode='participant'`); n != 3 {
		t.Fatalf("%d group members", n)
	}
	r.hello() // a second hello changes nothing
	if n := r.count(`SELECT COUNT(*) FROM chat_conv`); n != 3 {
		t.Fatalf("hello is not idempotent: %d conversations", n)
	}
	// a message, then Budi disappears from the PC
	adm := cred{admin: "admin-session-secret"}
	var directB int64
	r.db.QueryRow(`SELECT id FROM chat_conv WHERE key LIKE 'direct:%' AND id IN (SELECT conv_id FROM chat_member WHERE person_id=?)`, r.person(RoleChild, sidB)).Scan(&directB)
	if w := r.do(adm, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"history"}`, directB)); w.Code != 200 {
		t.Fatalf("send: %d %s", w.Code, w.Body)
	}
	r.children(sidA)
	r.hello()
	if n := r.count(`SELECT COUNT(*) FROM chat_person WHERE role='child' AND ref=? AND disabled_at IS NOT NULL`, sidB); n != 1 {
		t.Fatal("Budi should be disabled")
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_member WHERE person_id=? AND closed_at IS NULL`, r.person(RoleChild, sidB)); n != 0 {
		t.Fatalf("Budi still has %d open chats", n)
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_msg`); n != 1 {
		t.Fatal("history must stay")
	}
	if w := r.do(adm, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", directB), ""); w.Code != 200 || !strings.Contains(w.Body.String(), "history") {
		t.Fatalf("the admin still reads the closed chat: %d", w.Code)
	}
	// and he comes back
	r.children(sidA, sidB)
	r.hello()
	if n := r.count(`SELECT COUNT(*) FROM chat_member WHERE person_id=? AND closed_at IS NOT NULL`, r.person(RoleChild, sidB)); n != 0 {
		t.Fatal("a returning child gets the chats back")
	}
}

func TestAdminIsObserverOfEveryOtherChat(t *testing.T) {
	r, _, _, _ := ready(t)
	a, b := r.person(RoleChild, sidA), r.person(RoleChild, sidB)
	conv, err := r.core.EnsureDirect(context.Background(), a, b)
	if err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_member WHERE conv_id=? AND person_id=? AND mode='observer'`, conv, r.person(RoleAdmin, "")); n != 1 {
		t.Fatal("the admin must observe a chat between two children")
	}
}

func TestPendingAndRevokedDevicesAreNotAuthenticated(t *testing.T) {
	r := newRig(t)
	r.children(sidA)
	r.hello()
	for _, st := range []string{"pending", "revoked"} {
		c := cred{device: r.device("dev-"+st, sidA, KindPhone, st, nil)}
		if w := r.do(c, "GET", "/api/chat/me", ""); w.Code != 401 {
			t.Errorf("%s device: %d", st, w.Code)
		}
	}
	c := cred{device: r.device("dev-ok", sidA, KindPhone, "active", nil)}
	if w := r.do(c, "GET", "/api/chat/me", ""); w.Code != 200 {
		t.Errorf("active device: %d", w.Code)
	}
	r.exec(`UPDATE devices SET status='revoked' WHERE device_id='dev-ok'`)
	if w := r.do(c, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Errorf("a device revoked a moment ago: %d", w.Code)
	}
	if w := r.do(cred{device: "unknown"}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Errorf("unknown cookie: %d", w.Code)
	}
}

func TestPCDeviceAuthenticatesAsItsChild(t *testing.T) {
	r := newRig(t)
	r.children(sidA, sidB)
	r.hello()
	exp := r.now.Load() + 12*3600
	c := cred{device: r.device("pc-a", sidA, KindPC, "active", exp)}
	w := r.do(c, "GET", "/api/chat/me", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var me struct {
		PersonID int64  `json:"personId"`
		Role     string `json:"role"`
		Method   string `json:"method"`
		Convs    []any  `json:"convs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.PersonID != r.person(RoleChild, sidA) || me.Role != RoleChild || me.Method != "pc_session" {
		t.Fatalf("%+v", me)
	}
	r.now.Add(13 * 3600) // the session lasted 12 hours
	if w := r.do(c, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("expired PC session: %d", w.Code)
	}
}

func TestAdminSessionIsTheAdminPerson(t *testing.T) {
	r := newRig(t)
	tok := r.admin()
	w := r.do(cred{admin: tok}, "GET", "/api/chat/me", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"role":"admin"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_person WHERE role='admin'`); n != 1 {
		t.Fatalf("%d admin persons", n)
	}
	if w := r.do(cred{admin: "wrong"}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("%d", w.Code)
	}
}

func TestEnrolHookCreatesAdminAndLinksPasskeys(t *testing.T) {
	r := newRig(t)
	r.exec(`INSERT INTO admin_user(id, user_handle, created_at) VALUES(1, x'01', 1)`)
	r.exec(`INSERT INTO passkeys(credential_id, name, credential, created_at) VALUES(x'02','k',x'03',1)`)
	r.children(sidA)
	auth.OnAdminEnrolled(context.Background())
	adm := r.person(RoleAdmin, "")
	if n := r.count(`SELECT COUNT(*) FROM passkeys WHERE person_id=?`, adm); n != 1 {
		t.Fatal("passkey not linked to the admin person")
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_conv WHERE kind='direct'`); n != 1 {
		t.Fatal("the direct chat appears when the admin does")
	}
}

func TestEveryRouteWithTwoRealChildren(t *testing.T) {
	r, adm, a, b := ready(t)
	var directA int64
	r.db.QueryRow(`SELECT conv_id FROM chat_member WHERE person_id=? AND conv_id IN (SELECT id FROM chat_conv WHERE kind='direct')`, r.person(RoleChild, sidA)).Scan(&directA)
	w := r.do(a, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"to mama"}`, directA))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var sent struct {
		Msg chat.MsgView `json:"msg"`
	}
	json.Unmarshal(w.Body.Bytes(), &sent)
	if sent.Msg.Sender != r.person(RoleChild, sidA) {
		t.Fatal("sender is not child A")
	}
	routes := [][3]string{
		{"GET", fmt.Sprintf("/api/chat/msgs?conv=%d", directA), ""},
		{"POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0002","body":"x"}`, directA)},
		{"POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":%d}`, directA, sent.Msg.ID)},
		{"POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, sent.Msg.ID)},
	}
	for _, rt := range routes {
		if w := r.do(b, rt[0], rt[1], rt[2]); w.Code != 404 && w.Code != 403 {
			t.Errorf("child B %s %s: %d", rt[0], rt[1], w.Code)
		}
		if w := r.do(cred{}, rt[0], rt[1], rt[2]); w.Code != 401 {
			t.Errorf("anonymous %s %s: %d", rt[0], rt[1], w.Code)
		}
	}
	if w := r.do(adm, "GET", routes[0][1], ""); w.Code != 200 {
		t.Fatalf("admin reads it: %d", w.Code)
	}
	// Budi's /me does not list Ayu's direct chat.
	if w := r.do(b, "GET", "/api/chat/me", ""); strings.Contains(w.Body.String(), fmt.Sprintf(`"id":%d,"kind":"direct"`, directA)) {
		t.Fatal("me leaks another child's chat")
	}
}

func TestChildDeleteWithin15MinutesHidesFromSiblingsAdminKeepsOriginal(t *testing.T) {
	r, adm, a, b := ready(t)
	var group int64
	r.db.QueryRow(`SELECT id FROM chat_conv WHERE key='family'`).Scan(&group)
	w := r.do(a, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"regretted words"}`, group))
	var sent struct {
		Msg chat.MsgView `json:"msg"`
	}
	json.Unmarshal(w.Body.Bytes(), &sent)
	r.now.Add(10 * 60)
	if w := r.do(a, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, sent.Msg.ID)); w.Code != 200 {
		t.Fatalf("delete at 10 minutes: %d %s", w.Code, w.Body)
	}
	list := func(c cred) string {
		return r.do(c, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", group), "").Body.String()
	}
	if s := list(b); strings.Contains(s, "regretted") || !strings.Contains(s, `"deleted":true`) {
		t.Fatalf("sibling sees: %s", s)
	}
	if s := list(a); strings.Contains(s, "regretted") {
		t.Fatalf("the sender sees the text again: %s", s)
	}
	if s := list(adm); !strings.Contains(s, `"original":"regretted words"`) {
		t.Fatalf("admin lost the original: %s", s)
	}
	// 16 minutes: too late
	w = r.do(a, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0002","body":"too late"}`, group))
	json.Unmarshal(w.Body.Bytes(), &sent)
	r.now.Add(16 * 60)
	if w := r.do(a, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, sent.Msg.ID)); w.Code != 403 {
		t.Fatalf("delete after 16 minutes: %d", w.Code)
	}
}

func TestAdminDeleteLeavesTombstone(t *testing.T) {
	r, adm, a, b := ready(t)
	var group int64
	r.db.QueryRow(`SELECT id FROM chat_conv WHERE key='family'`).Scan(&group)
	r.now.Add(0)
	w := r.do(a, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"rude"}`, group))
	var sent struct {
		Msg chat.MsgView `json:"msg"`
	}
	json.Unmarshal(w.Body.Bytes(), &sent)
	r.now.Add(3 * 3600)
	if w := r.do(b, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, sent.Msg.ID)); w.Code != 403 {
		t.Fatalf("a child deleting another's message: %d", w.Code)
	}
	w = r.do(adm, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, sent.Msg.ID))
	if w.Code != 200 || strings.Contains(w.Body.String(), "rude") {
		t.Fatalf("admin delete: %d %s", w.Code, w.Body)
	}
	var body string
	var by int64
	r.db.QueryRow(`SELECT body, deleted_by FROM chat_msg WHERE id=?`, sent.Msg.ID).Scan(&body, &by)
	if body != "" || by != r.person(RoleAdmin, "") {
		t.Fatalf("row: %q by %d", body, by)
	}
	if n := r.count(`SELECT COUNT(*) FROM chat_msg WHERE id=?`, sent.Msg.ID); n != 1 {
		t.Fatal("the tombstone row stays")
	}
}

func TestQuietHoursDefaultForChildren(t *testing.T) {
	r, _, _, _ := ready(t)
	p := NewFamilyPolicy(r.db, 0)
	a := r.person(RoleChild, sidA)
	if f, to := p.QuietHours(a); f != "21:30" || to != "06:30" {
		t.Fatalf("default %s-%s", f, to)
	}
	r.exec(`INSERT INTO chat_person_pref(person_id, quiet_from, quiet_to) VALUES(?,?,?)`, a, "20:00", "07:00")
	if f, to := p.QuietHours(a); f != "20:00" || to != "07:00" {
		t.Fatalf("custom %s-%s", f, to)
	}
	if f, to := p.QuietHours(r.person(RoleAdmin, "")); f != "" || to != "" {
		t.Fatalf("admin %s-%s", f, to)
	}
}
