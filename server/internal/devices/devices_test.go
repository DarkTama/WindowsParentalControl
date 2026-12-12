package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

const origin = "https://pc.test"
const pcID = "pc1"
const sid = "S-1-5-21-1-2-3-1001"

type notice struct {
	Op   string
	Args map[string]any
}

type fakeTunnel struct {
	mu     sync.Mutex
	online bool
	notes  []notice
}

func (f *fakeTunnel) Online() bool { return f.online }
func (f *fakeTunnel) Forward(context.Context, app.Req) (app.Res, error) {
	return app.Res{}, fmt.Errorf("offline")
}
func (f *fakeTunnel) Call(context.Context, string, any) (json.RawMessage, error) {
	return nil, fmt.Errorf("offline")
}
func (f *fakeTunnel) Notify(_ context.Context, op string, args any) error {
	b, _ := json.Marshal(args)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	f.mu.Lock()
	f.notes = append(f.notes, notice{op, m})
	f.mu.Unlock()
	return nil
}

type env struct {
	t   *testing.T
	s   *Service
	db  *store.DB
	tun *fakeTunnel
	mux *http.ServeMux
	now atomic.Int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, tun: &fakeTunnel{}}
	e.now.Store(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC).Unix())
	d := app.Deps{
		Cfg: config.Config{Origin: origin, DeviceIdleDays: 180}, DB: db, Tunnel: e.tun,
		Limits: app.DefaultLimits(), Now: func() time.Time { return time.Unix(e.now.Load(), 0) },
	}
	e.s = New(d)
	e.mux = http.NewServeMux()
	e.s.Mount(e.mux)
	return e
}

func (e *env) advance(d time.Duration) { e.now.Add(int64(d / time.Second)) }

func (e *env) createToken(child string, approval bool) string {
	e.t.Helper()
	args, _ := json.Marshal(linkCreateArgs{ChildSid: child, ChildName: "Budi", RequireApproval: approval})
	out, err := e.s.rpcLinkCreate(context.Background(), pcID, args)
	if err != nil {
		e.t.Fatalf("link.create: %v", err)
	}
	url := out.(LinkCreateResult).URL
	_, tok, _ := strings.Cut(url, "#")
	return tok
}

func (e *env) post(path, body, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Origin", origin)
	req.RemoteAddr = ip + ":1234"
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *env) redeem(tok, ip string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"token": tok, "deviceName": "Pixel"})
	return e.post("/api/vps/link/redeem", string(b), ip)
}

func cookieOf(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	return nil
}

func (e *env) identify(c *http.Cookie) (string, string, bool, *httptest.ResponseRecorder) {
	req := httptest.NewRequest("GET", "/request", nil)
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	sidOut, id, ok := e.s.Identify(rec, req)
	return sidOut, id, ok, rec
}

func (e *env) count(q string, args ...any) int {
	var n int
	if err := e.db.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// link makes a device and returns its cookie.
func (e *env) link(child string, ip string) *http.Cookie {
	e.t.Helper()
	rec := e.redeem(e.createToken(child, false), ip)
	if rec.Code != 200 {
		e.t.Fatalf("redeem: %d %s", rec.Code, rec.Body)
	}
	return cookieOf(rec)
}

func TestRedeemOnceOnlyUnderRace(t *testing.T) {
	e := newEnv(t)
	tok := e.createToken(sid, false)
	var wg sync.WaitGroup
	var ok, bad atomic.Int32
	bodies := make(chan string, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec := e.redeem(tok, fmt.Sprintf("10.0.0.%d", i))
			if rec.Code == 200 {
				ok.Add(1)
			} else {
				bad.Add(1)
				bodies <- rec.Body.String()
			}
		}(i)
	}
	wg.Wait()
	close(bodies)
	if ok.Load() != 1 || bad.Load() != 19 {
		t.Fatalf("ok=%d bad=%d", ok.Load(), bad.Load())
	}
	first := ""
	for b := range bodies {
		if first == "" {
			first = b
		} else if b != first {
			t.Fatalf("failures differ: %q vs %q", first, b)
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM devices`); n != 1 {
		t.Fatalf("devices rows = %d", n)
	}
}

func TestRedeemExpiresAtTwoMinutes(t *testing.T) {
	e := newEnv(t)
	tok := e.createToken(sid, false)
	e.advance(2*time.Minute + time.Second)
	rec := e.redeem(tok, "10.0.0.1")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), CodeLinkFailed) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	tok = e.createToken(sid, false)
	e.advance(2*time.Minute - time.Second)
	if rec := e.redeem(tok, "10.0.0.2"); rec.Code != 200 {
		t.Fatalf("within window: %d %s", rec.Code, rec.Body)
	}
}

func TestOpeningLinkPageDoesNotConsumeToken(t *testing.T) {
	e := newEnv(t)
	tok := e.createToken(sid, false)
	for _, path := range []string{"/link", "/link?utm=preview"} { // browsers never send the #fragment
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "link.js") {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	b, _ := json.Marshal(map[string]string{"token": tok})
	rec := e.post("/api/vps/link/peek", string(b), "10.0.0.9")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Budi") {
		t.Fatalf("peek: %d %s", rec.Code, rec.Body)
	}
	if rec := e.post("/api/vps/link/peek", `{"token":"NOPE"}`, "10.0.0.9"); rec.Code != 404 {
		t.Fatalf("peek junk: %d", rec.Code)
	}
	if rec := e.redeem(tok, "10.0.0.1"); rec.Code != 200 {
		t.Fatalf("redeem after open: %d %s", rec.Code, rec.Body)
	}
}

func TestNewTokenReplacesOlderOpenToken(t *testing.T) {
	e := newEnv(t)
	old := e.createToken(sid, false)
	fresh := e.createToken(sid, false)
	if rec := e.redeem(old, "10.0.0.1"); rec.Code != 400 {
		t.Fatalf("old token: %d", rec.Code)
	}
	if rec := e.redeem(fresh, "10.0.0.2"); rec.Code != 200 {
		t.Fatalf("new token: %d", rec.Code)
	}
}

func TestSixthDeviceRefused(t *testing.T) {
	e := newEnv(t)
	e.link(sid, "10.0.0.0")
	// Four more live phones. Linking them one by one would not do: a second
	// pending scan supersedes the first (see TestNewPendingSupersedesOlderPending).
	for i := 1; i < 5; i++ {
		e.seed(fmt.Sprintf("dev-fill-%d", i), sid, StatusActive)
	}
	args, _ := json.Marshal(linkCreateArgs{ChildSid: sid, ChildName: "Budi"})
	if _, err := e.s.rpcLinkCreate(context.Background(), pcID, args); err == nil || err.Error() != CodeDeviceCap {
		t.Fatalf("link.create err = %v", err)
	}
	// A token made before the cap was reached (a race with another link).
	tok := "SIXTHTOKEN"
	if _, err := e.db.Exec(`INSERT INTO link_tokens(token_hash,pc_id,child_sid,created_at,expires_at) VALUES(?,?,?,?,?)`,
		store.Hash(tok), pcID, sid, e.now.Load(), e.now.Load()+120); err != nil {
		t.Fatal(err)
	}
	rec := e.redeem(tok, "10.0.1.1")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), CodeDeviceCap) {
		t.Fatalf("sixth: %d %s", rec.Code, rec.Body)
	}
	if n := e.count(`SELECT COUNT(*) FROM devices`); n != 5 {
		t.Fatalf("devices = %d", n)
	}
	// A refused link does not spend the token: revoke one and it works.
	var id string
	_ = e.db.QueryRow(`SELECT device_id FROM devices LIMIT 1`).Scan(&id)
	if err := e.s.Revoke(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if rec := e.redeem(tok, "10.0.1.2"); rec.Code != 200 {
		t.Fatalf("after revoke: %d %s", rec.Code, rec.Body)
	}
}

func TestLinkTokensPerChildPerHour(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		e.createToken(sid, false)
	}
	args, _ := json.Marshal(linkCreateArgs{ChildSid: sid, ChildName: "Budi"})
	if _, err := e.s.rpcLinkCreate(context.Background(), pcID, args); err == nil || err.Error() != CodeLinkRate {
		t.Fatalf("6th token err = %v", err)
	}
	e.advance(time.Hour + time.Second)
	e.createToken(sid, false)
}

func TestRevokeWorksWithPCOffline(t *testing.T) {
	e := newEnv(t)
	e.tun.online = false
	c := e.link(sid, "10.0.0.1")
	if _, _, ok, _ := e.identify(c); !ok {
		t.Fatal("device should be known")
	}
	var id string
	_ = e.db.QueryRow(`SELECT device_id FROM devices`).Scan(&id)
	body, _ := json.Marshal(map[string]string{"id": id})
	// Until auth sets RequireAdmin, the admin routes are closed.
	if rec := e.post("/api/vps/devices/revoke", string(body), "10.0.0.5"); rec.Code != 401 {
		t.Fatalf("unauthenticated revoke: %d", rec.Code)
	}
	old := RequireAdmin
	RequireAdmin = func(next http.Handler) http.Handler { return next }
	t.Cleanup(func() { RequireAdmin = old })
	mux := http.NewServeMux()
	e.s.Mount(mux)
	e.mux = mux
	if rec := e.post("/api/vps/devices/revoke", string(body), "10.0.0.5"); rec.Code != 200 {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	_, _, ok, rec := e.identify(c)
	if ok {
		t.Fatal("revoked device still accepted")
	}
	if cl := cookieOf(rec); cl == nil || cl.MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", cl)
	}
	req := httptest.NewRequest("GET", "/api/vps/devices", nil)
	lr := httptest.NewRecorder()
	e.mux.ServeHTTP(lr, req)
	if lr.Code != 200 || !strings.Contains(lr.Body.String(), `"revoked":true`) {
		t.Fatalf("list: %d %s", lr.Code, lr.Body)
	}
	found := false
	for _, n := range e.tun.notes {
		if n.Op == "device.revoked" && n.Args["deviceId"] == id {
			found = true
		}
	}
	if !found {
		t.Fatal("device.revoked not notified")
	}
}

func TestRevokedCookieInFlight(t *testing.T) {
	e := newEnv(t)
	c := e.link(sid, "10.0.0.1")
	if _, _, ok, _ := e.identify(c); !ok {
		t.Fatal("before revoke")
	}
	var id string
	_ = e.db.QueryRow(`SELECT device_id FROM devices`).Scan(&id)
	if err := e.s.Revoke(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := e.identify(c); ok {
		t.Fatal("after revoke")
	}
	if err := e.s.Revoke(context.Background(), id); err == nil {
		t.Fatal("second revoke should say not found")
	}
}

func TestIdleDeviceExpires(t *testing.T) {
	e := newEnv(t)
	c := e.link(sid, "10.0.0.1")
	e.advance(179 * 24 * time.Hour)
	if _, _, ok, _ := e.identify(c); !ok {
		t.Fatal("179 days idle should still work")
	}
	e.advance(181 * 24 * time.Hour)
	_, _, ok, rec := e.identify(c)
	if ok {
		t.Fatal("181 days idle accepted")
	}
	if cl := cookieOf(rec); cl == nil || cl.MaxAge >= 0 {
		t.Fatal("cookie not cleared")
	}
}

func TestPendingDeviceRejectedUntilApproved(t *testing.T) {
	e := newEnv(t)
	rec := e.redeem(e.createToken(sid, true), "10.0.0.1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "pending") {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body)
	}
	c := cookieOf(rec)
	if _, _, ok, _ := e.identify(c); ok {
		t.Fatal("pending device accepted")
	}
	var id string
	_ = e.db.QueryRow(`SELECT device_id FROM devices`).Scan(&id)
	args, _ := json.Marshal(map[string]string{"id": id})
	if _, err := e.s.rpcDevicesApprove(context.Background(), pcID, args); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := e.identify(c); !ok {
		t.Fatal("approved device rejected")
	}
}

func TestDeviceKeyStoredHashedOnly(t *testing.T) {
	e := newEnv(t)
	tok := e.createToken(sid, false)
	c := cookieOf(e.redeem(tok, "10.0.0.1"))
	if c == nil || len(c.Value) < 40 {
		t.Fatal("no cookie")
	}
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie flags: %+v", c)
	}
	e.db.Exec(`PRAGMA wal_checkpoint(FULL)`)
	for _, f := range []string{e.db.Path, e.db.Path + "-wal"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if bytes.Contains(b, []byte(c.Value)) || bytes.Contains(b, []byte(tok)) {
			t.Fatalf("secret found in %s", f)
		}
	}
}

func TestRedeemRateLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		if rec := e.redeem("JUNK", "10.9.9.9"); rec.Code != 400 {
			t.Fatalf("try %d: %d", i, rec.Code)
		}
	}
	rec := e.redeem("JUNK", "10.9.9.9")
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("6th: %d", rec.Code)
	}
	if rec := e.redeem("JUNK", "10.9.9.8"); rec.Code != 400 {
		t.Fatalf("other IP: %d", rec.Code)
	}
}

func TestLinkNotifiesPC(t *testing.T) {
	e := newEnv(t)
	e.link(sid, "10.0.0.1")
	if len(e.tun.notes) != 1 {
		t.Fatalf("notes = %v", e.tun.notes)
	}
	n := e.tun.notes[0]
	if n.Op != "device.linked" || n.Args["childName"] != "Budi" || n.Args["deviceName"] != "Pixel" || n.Args["childSid"] != sid || n.Args["deviceId"] == "" {
		t.Fatalf("notice = %+v", n)
	}
}

func TestRedeemNeedsSameOrigin(t *testing.T) {
	e := newEnv(t)
	tok := e.createToken(sid, false)
	req := httptest.NewRequest("POST", "/api/vps/link/redeem", strings.NewReader(`{"token":"`+tok+`"}`))
	req.Header.Set("Origin", "https://evil.test")
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross-origin: %d", rec.Code)
	}
	if rec := e.redeem(tok, "10.0.0.1"); rec.Code != 200 {
		t.Fatalf("token should survive: %d", rec.Code)
	}
}

func TestDevicesListRPC(t *testing.T) {
	e := newEnv(t)
	e.link(sid, "10.0.0.1")
	out, err := e.s.rpcDevicesList(context.Background(), pcID, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out)
	for _, want := range []string{`"childName":"Budi"`, `"name":"Pixel"`, `"kind":"phone"`, `"status":"active"`, `"revoked":false`, sid} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("missing %s in %s", want, b)
		}
	}
}

func TestComposeIdentity(t *testing.T) {
	e := newEnv(t)
	c := e.link(sid, "10.0.0.1")
	req := httptest.NewRequest("GET", "/request", nil)
	if id := e.s.Compose(req); id.Role != "anon" {
		t.Fatalf("no cookie: %+v", id)
	}
	req.AddCookie(c)
	if id := e.s.Compose(req); id.Role != "child" || id.ChildSid != sid || id.DeviceID == "" {
		t.Fatalf("device: %+v", id)
	}
	AdminSession = func(*http.Request) bool { return true }
	t.Cleanup(func() { AdminSession = nil })
	if id := e.s.Compose(req); id.Role != "admin" {
		t.Fatalf("admin first: %+v", id)
	}
}

func TestRegisterWiresTunnelHooks(t *testing.T) {
	e := newEnv(t)
	Register(http.NewServeMux(), e.s.d)
	if tunnel.Identify == nil || Default == nil {
		t.Fatal("hooks not set")
	}
}

// createLink is createToken plus the 6-digit code from the same link.create.
func (e *env) createLink(child string) (tok, code string) {
	e.t.Helper()
	args, _ := json.Marshal(linkCreateArgs{ChildSid: child, ChildName: "Budi"})
	out, err := e.s.rpcLinkCreate(context.Background(), pcID, args)
	if err != nil {
		e.t.Fatalf("link.create: %v", err)
	}
	res := out.(LinkCreateResult)
	_, tok, _ = strings.Cut(res.URL, "#")
	return tok, res.Code
}

func (e *env) byCode(path, code, ip string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"code": code, "deviceName": "Pixel"})
	return e.post(path, string(b), ip)
}

func TestLinkCodeShapeAndPeekRedeem(t *testing.T) {
	e := newEnv(t)
	_, code := e.createLink(sid)
	if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		t.Fatalf("code %q", code)
	}
	if rec := e.byCode("/api/vps/link/peek", code[:3]+" "+code[3:], "10.1.0.1"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Budi") {
		t.Fatalf("peek: %d %s", rec.Code, rec.Body)
	}
	// Peek spends nothing.
	rec := e.byCode("/api/vps/link/redeem", code, "10.1.0.1")
	if rec.Code != 200 || cookieOf(rec) == nil {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body)
	}
	if rec := e.byCode("/api/vps/link/redeem", code, "10.1.0.2"); rec.Code != 400 {
		t.Fatalf("second use: %d", rec.Code)
	}
}

func TestLinkCodeExpires(t *testing.T) {
	e := newEnv(t)
	_, code := e.createLink(sid)
	e.advance(2*time.Minute + time.Second)
	if rec := e.byCode("/api/vps/link/peek", code, "10.2.0.1"); rec.Code != 404 {
		t.Fatalf("peek expired: %d", rec.Code)
	}
	if rec := e.byCode("/api/vps/link/redeem", code, "10.2.0.1"); rec.Code != 400 {
		t.Fatalf("redeem expired: %d", rec.Code)
	}
}

func TestLinkCodeAndTokenConsumeEachOther(t *testing.T) {
	e := newEnv(t)
	tok, code := e.createLink(sid)
	if rec := e.redeem(tok, "10.3.0.1"); rec.Code != 200 {
		t.Fatalf("token: %d", rec.Code)
	}
	if rec := e.byCode("/api/vps/link/redeem", code, "10.3.0.2"); rec.Code != 400 {
		t.Fatalf("code after token: %d", rec.Code)
	}
	tok, code = e.createLink("S-1-5-21-1-2-3-1002")
	if rec := e.byCode("/api/vps/link/redeem", code, "10.3.0.3"); rec.Code != 200 {
		t.Fatalf("code: %d", rec.Code)
	}
	if rec := e.redeem(tok, "10.3.0.4"); rec.Code != 400 {
		t.Fatalf("token after code: %d", rec.Code)
	}
}

func TestNewLinkReplacesOldCodeToo(t *testing.T) {
	e := newEnv(t)
	_, old := e.createLink(sid)
	_, fresh := e.createLink(sid)
	if old != fresh {
		if rec := e.byCode("/api/vps/link/peek", old, "10.4.0.1"); rec.Code != 404 {
			t.Fatalf("old code still works: %d", rec.Code)
		}
	}
	if rec := e.byCode("/api/vps/link/peek", fresh, "10.4.0.1"); rec.Code != 200 {
		t.Fatalf("fresh code: %d", rec.Code)
	}
}

func TestWrongCodeIsGenericAndLimited(t *testing.T) {
	e := newEnv(t)
	_, code := e.createLink(sid)
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	var first string
	for i := 0; i < 5; i++ {
		rec := e.byCode("/api/vps/link/peek", wrong, "10.5.0.1")
		if rec.Code != 404 {
			t.Fatalf("try %d: %d", i, rec.Code)
		}
		if i == 0 {
			first = rec.Body.String()
		}
	}
	// Malformed input looks the same as a wrong code.
	if rec := e.byCode("/api/vps/link/peek", "12ab56", "10.5.0.9"); rec.Code != 404 || rec.Body.String() != first {
		t.Fatalf("malformed: %d %s vs %s", rec.Code, rec.Body, first)
	}
	// The sixth lookup from this IP is refused, even with the right code.
	if rec := e.byCode("/api/vps/link/peek", code, "10.5.0.1"); rec.Code != 429 {
		t.Fatalf("sixth: %d", rec.Code)
	}
	if rec := e.byCode("/api/vps/link/redeem", code, "10.5.0.1"); rec.Code != 429 {
		t.Fatalf("redeem while blocked: %d", rec.Code)
	}
	// Another address is unaffected; the same one is free again after 10 minutes.
	if rec := e.byCode("/api/vps/link/peek", code, "10.5.0.2"); rec.Code != 200 {
		t.Fatalf("other ip: %d", rec.Code)
	}
	e.advance(codeFailWindow + time.Second)
	e.createLink(sid)
	if rec := e.byCode("/api/vps/link/peek", wrong, "10.5.0.1"); rec.Code == 429 {
		t.Fatal("still blocked after the window")
	}
}

func TestLinkCodesUniqueAmongLive(t *testing.T) {
	e := newEnv(t)
	e.s.d.Limits.LinkTokensPerHr = 10000
	seen := map[string]bool{}
	for i := 0; i < 300; i++ {
		_, code := e.createLink(fmt.Sprintf("S-1-5-21-1-2-3-%d", 2000+i))
		if seen[code] {
			t.Fatalf("duplicate live code %s", code)
		}
		seen[code] = true
	}
}

func TestNormCode(t *testing.T) {
	for in, want := range map[string]string{"123456": "123456", "123 456": "123456", " 123-456 ": "123456", "12345": "", "1234567": "", "12a456": "", "": ""} {
		if got := normCode(in); got != want {
			t.Errorf("normCode(%q)=%q want %q", in, got, want)
		}
	}
}

func TestSecondPhoneIsPendingAndApproveRevokesOld(t *testing.T) {
	e := newEnv(t)
	var gone []string
	e.s.OnCredentialGone = func(id string) { gone = append(gone, id) }

	c1 := e.link(sid, "10.0.0.1")
	if _, _, ok, _ := e.identify(c1); !ok {
		t.Fatal("first phone should be active")
	}
	rec2 := e.redeem(e.createToken(sid, false), "10.0.0.2")
	if rec2.Code != 200 || !strings.Contains(rec2.Body.String(), `"status":"pending"`) {
		t.Fatalf("second phone: %d %s", rec2.Code, rec2.Body)
	}
	c2 := cookieOf(rec2)
	if _, _, ok, _ := e.identify(c2); ok {
		t.Fatal("second phone must be pending until approved")
	}

	list, err := e.s.List(context.Background(), pcID)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v %+v", err, list)
	}
	var id1, id2 string
	for _, d := range list {
		if d.Status == StatusPending {
			id2 = d.ID
			if d.PendingSince == nil || *d.PendingSince != d.CreatedAt {
				t.Fatalf("missing pendingSince on %+v", d)
			}
		} else if d.Status == StatusActive {
			id1 = d.ID
			if d.PendingSince != nil {
				t.Fatalf("active device should not have pendingSince: %+v", d)
			}
		}
	}
	if id1 == "" || id2 == "" {
		t.Fatalf("expected active + pending: %+v", list)
	}

	e.tun.mu.Lock()
	e.tun.notes = nil
	e.tun.mu.Unlock()
	if err := e.s.Approve(context.Background(), id2); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if _, _, ok, _ := e.identify(c2); !ok {
		t.Fatal("approved phone must authenticate")
	}
	if _, _, ok, _ := e.identify(c1); ok {
		t.Fatal("old phone must be revoked")
	}
	if len(gone) != 1 || gone[0] != id1 {
		t.Fatalf("OnCredentialGone = %v, want [%s]", gone, id1)
	}
	e.tun.mu.Lock()
	notes := append([]notice(nil), e.tun.notes...)
	e.tun.mu.Unlock()
	if len(notes) != 2 || notes[0].Op != "device.linked" || notes[1].Op != "device.revoked" {
		t.Fatalf("unexpected notes order: %+v", notes)
	}
}

func TestPCDeviceExcludedFromPhoneCap(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		if _, err := e.db.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, kind, expires_at)
			VALUES(?,?,?,?,?,?,?,?,?)`,
			fmt.Sprintf("pc-%d", i), pcID, sid, store.Hash(fmt.Sprintf("k-%d", i)), "PC", StatusActive, e.now.Load(), KindPC, e.now.Load()+3600); err != nil {
			t.Fatal(err)
		}
	}
	rec := e.redeem(e.createToken(sid, false), "10.0.0.1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"active"`) {
		t.Fatalf("first phone with 5 pc devices: %d %s", rec.Code, rec.Body)
	}
}

func TestExpiredPCDeviceRejectedByIdentifyAndSwept(t *testing.T) {
	e := newEnv(t)
	var gone []string
	e.s.OnCredentialGone = func(id string) { gone = append(gone, id) }

	exp := e.now.Load() + 12*3600
	if _, err := e.db.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, kind, expires_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		"pc-1", pcID, sid, store.Hash("pc-secret-1"), "PC · Budi", StatusActive, e.now.Load(), KindPC, exp); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := e.identify(&http.Cookie{Name: CookieName, Value: "pc-secret-1"}); !ok {
		t.Fatal("pc device should work before expiry")
	}
	e.advance(12*time.Hour + time.Second)
	if _, _, ok, rec := e.identify(&http.Cookie{Name: CookieName, Value: "pc-secret-1"}); ok || cookieOf(rec) == nil || cookieOf(rec).MaxAge >= 0 {
		t.Fatalf("expired pc device must be rejected and cookie cleared: ok=%v", ok)
	}
	if len(gone) != 1 || gone[0] != "pc-1" {
		t.Fatalf("gone=%v", gone)
	}

	// SweepExpiredPC revokes expired active PC devices without needing a request.
	if _, err := e.db.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, kind, expires_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		"pc-2", pcID, sid, store.Hash("pc-secret-2"), "PC · Budi", StatusActive, e.now.Load(), KindPC, e.now.Load()-1); err != nil {
		t.Fatal(err)
	}
	n, err := e.s.SweepExpiredPC(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("SweepExpiredPC n=%d err=%v", n, err)
	}
	if len(gone) != 2 || gone[1] != "pc-2" {
		t.Fatalf("gone after sweep=%v", gone)
	}
}

func TestSweepPendingExpiresAfterSevenDays(t *testing.T) {
	e := newEnv(t)
	var expiredID string
	var gone []string
	e.s.OnPendingExpired = func(_ context.Context, id string) { expiredID = id }
	e.s.OnCredentialGone = func(id string) { gone = append(gone, id) }

	e.redeem(e.createToken(sid, true), "10.0.0.1")
	e.advance(6*24*time.Hour + 23*time.Hour)
	if n, err := e.s.SweepPending(context.Background()); err != nil || n != 0 {
		t.Fatalf("too early sweep: n=%d err=%v", n, err)
	}
	e.advance(2 * time.Hour)
	if n, err := e.s.SweepPending(context.Background()); err != nil || n != 1 {
		t.Fatalf("7 day sweep: n=%d err=%v", n, err)
	}
	if expiredID == "" || len(gone) != 1 || gone[0] != expiredID {
		t.Fatalf("expiredID=%q gone=%v", expiredID, gone)
	}
}

func TestUnlinkedPageSendsLinkedVisitorsHome(t *testing.T) {
	e := newEnv(t)
	get := func(c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/v/unlinked.html", nil)
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, r)
		return w
	}
	if w := get(nil); w.Code != 200 {
		t.Fatalf("anon: %d", w.Code)
	}
	if w := get(e.link(sid, "10.0.0.1")); w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatalf("linked child: %d %q", w.Code, w.Header().Get("Location"))
	}
	AdminSession = func(*http.Request) bool { return true }
	t.Cleanup(func() { AdminSession = nil })
	if w := get(nil); w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatalf("admin: %d %q", w.Code, w.Header().Get("Location"))
	}
}
