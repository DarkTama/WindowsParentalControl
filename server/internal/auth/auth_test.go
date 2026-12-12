package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/devices"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

const origin = "https://pc.example.com"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type fakeTunnel struct {
	mu    sync.Mutex
	calls []string
	ch    chan string
}

func (f *fakeTunnel) Online() bool { return true }
func (f *fakeTunnel) Forward(context.Context, app.Req) (app.Res, error) {
	return app.Res{}, nil
}
func (f *fakeTunnel) Call(context.Context, string, any) (json.RawMessage, error) { return nil, nil }
func (f *fakeTunnel) Notify(_ context.Context, op string, _ any) error {
	f.ch <- op
	return nil
}

type env struct {
	svc  *Service
	t    *testing.T
	d    app.Deps
	clk  *clock
	h    http.Handler
	tun  *fakeTunnel
	rp   virtualwebauthn.RelyingParty
	auth virtualwebauthn.Authenticator
	cred virtualwebauthn.Credential
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	tun := &fakeTunnel{ch: make(chan string, 8)}
	d := app.Deps{
		Cfg: config.Config{Domain: "pc.example.com", Origin: origin, TLSMode: "dev", TunnelPath: "/tunnel"},
		DB:  db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Limits: app.DefaultLimits(), Now: clk.Now, Tunnel: tun,
	}
	mux := http.NewServeMux()
	svc, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	svc.Mount(mux)
	return &env{
		svc: svc, t: t, d: d, clk: clk, tun: tun, h: app.Handler(d, mux),
		rp:   virtualwebauthn.RelyingParty{Name: "Parental Control", ID: "pc.example.com", Origin: origin},
		auth: virtualwebauthn.NewAuthenticator(), cred: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
}

func (e *env) do(method, path string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return e.doWith(method, path, body, map[string]string{"Origin": origin}, cookies...)
}

func (e *env) doWith(method, path string, body any, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rdr)
	r.RemoteAddr = "203.0.113.7:5555"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) invite() string {
	tok, err := NewEnrolToken(e.d, "test")
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// enrol runs the whole enrolment ceremony with the virtual authenticator.
func (e *env) enrol(tok string) *httptest.ResponseRecorder {
	begin := e.do("POST", "/auth/enroll/begin", map[string]any{"token": tok})
	if begin.Code != 200 {
		return begin
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(begin.Body.String())
	if err != nil {
		e.t.Fatalf("attestation options: %v", err)
	}
	resp := virtualwebauthn.CreateAttestationResponse(e.rp, e.auth, e.cred, *opts)
	e.auth.AddCredential(e.cred)
	w := e.do("POST", "/auth/enroll/finish", map[string]any{"token": tok, "name": "Test phone", "credential": json.RawMessage(resp)})
	var h []byte
	if e.d.DB.QueryRow(`SELECT user_handle FROM admin_user`).Scan(&h) == nil {
		e.auth.Options.UserHandle = h // a real discoverable credential returns the user handle
	}
	return w
}

func (e *env) loginBegin() (*httptest.ResponseRecorder, *virtualwebauthn.AssertionOptions) {
	begin := e.do("POST", "/auth/login/begin", map[string]any{})
	if begin.Code != 200 {
		return begin, nil
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(begin.Body.String())
	if err != nil {
		e.t.Fatalf("assertion options: %v", err)
	}
	return begin, opts
}

func (e *env) login(remember bool) *httptest.ResponseRecorder {
	e.cred.Counter++
	return e.loginNoBump(remember)
}

func (e *env) loginNoBump(remember ...bool) *httptest.ResponseRecorder {
	begin, opts := e.loginBegin()
	if opts == nil {
		return begin
	}
	resp := virtualwebauthn.CreateAssertionResponse(e.rp, e.auth, e.cred, *opts)
	return e.do("POST", "/auth/login/finish", map[string]any{"credential": json.RawMessage(resp), "remember": len(remember) > 0 && remember[0]})
}

func cookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (e *env) enrolAndLogin(remember bool) *http.Cookie {
	e.t.Helper()
	if w := e.enrol(e.invite()); w.Code != 200 {
		e.t.Fatalf("enrol: %d %s", w.Code, w.Body)
	}
	w := e.login(remember)
	if w.Code != 200 {
		e.t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return cookie(w, AdminCookie)
}

func TestEnrolIssuesSession(t *testing.T) {
	e := newEnv(t)
	w := e.enrol(e.invite())
	if w.Code != 200 {
		t.Fatalf("enrol: %d %s", w.Code, w.Body)
	}
	c := cookie(w, AdminCookie)
	if c == nil {
		t.Fatal("no session cookie after enrol")
	}
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie flags: %+v", c)
	}
	if int(e.d.Limits.AdminSession.Seconds()) != c.MaxAge {
		t.Fatalf("lifetime %d, want %v", c.MaxAge, e.d.Limits.AdminSession)
	}
	var signed struct{ SignedIn bool }
	json.Unmarshal(e.do("GET", "/auth/session", nil, c).Body.Bytes(), &signed)
	if !signed.SignedIn {
		t.Fatal("/auth/session says signed out")
	}
}

func TestEnrolBadTokenIssuesNoSession(t *testing.T) {
	e := newEnv(t)
	tok := e.invite()
	if w := e.enrol(tok); w.Code != 200 {
		t.Fatalf("first use: %d", w.Code)
	}
	if w := e.do("POST", "/auth/enroll/begin", map[string]any{"token": tok}); w.Code != 400 || cookie(w, AdminCookie) != nil {
		t.Fatalf("used token: %d", w.Code)
	}
	tok2 := e.invite()
	e.clk.Add(10*time.Minute + time.Second)
	w := e.do("POST", "/auth/enroll/finish", map[string]any{"token": tok2, "credential": json.RawMessage(`{}`)})
	if w.Code == 200 || cookie(w, AdminCookie) != nil {
		t.Fatalf("expired token: %d", w.Code)
	}
}

func TestEnrolTokenSingleUseAndExpires(t *testing.T) {
	e := newEnv(t)
	tok := e.invite()
	if w := e.enrol(tok); w.Code != 200 {
		t.Fatalf("first use: %d %s", w.Code, w.Body)
	}
	second := e.do("POST", "/auth/enroll/begin", map[string]any{"token": tok})
	if second.Code != 400 {
		t.Fatalf("second use: %d", second.Code)
	}
	tok2 := e.invite()
	e.clk.Add(10*time.Minute + time.Second)
	late := e.do("POST", "/auth/enroll/begin", map[string]any{"token": tok2})
	unknown := e.do("POST", "/auth/enroll/begin", map[string]any{"token": "nope"})
	if late.Code != 400 || unknown.Code != 400 {
		t.Fatalf("late %d unknown %d", late.Code, unknown.Code)
	}
	if late.Body.String() != second.Body.String() || late.Body.String() != unknown.Body.String() {
		t.Fatalf("errors differ: %q %q %q", second.Body, late.Body, unknown.Body)
	}
}

func TestEnrolTokenExpiresBetweenBeginAndFinish(t *testing.T) {
	e := newEnv(t)
	tok := e.invite()
	begin := e.do("POST", "/auth/enroll/begin", map[string]any{"token": tok})
	opts, _ := virtualwebauthn.ParseAttestationOptions(begin.Body.String())
	resp := virtualwebauthn.CreateAttestationResponse(e.rp, e.auth, e.cred, *opts)
	e.clk.Add(10*time.Minute + time.Second)
	w := e.do("POST", "/auth/enroll/finish", map[string]any{"token": tok, "credential": json.RawMessage(resp)})
	if w.Code == 200 {
		t.Fatal("expired token accepted at finish")
	}
}

func TestFirstPasskeyEnrolThenLogin(t *testing.T) {
	e := newEnv(t)
	c := e.enrolAndLogin(false)
	if c == nil {
		t.Fatal("no admin cookie")
	}
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie flags: %+v", c)
	}
	if ok, _ := Identify(e.d, requestWith(c)); !ok {
		t.Fatal("session not recognised")
	}
	var signed struct{ SignedIn bool }
	w := e.do("GET", "/auth/session", nil, c)
	json.Unmarshal(w.Body.Bytes(), &signed)
	if !signed.SignedIn {
		t.Fatal("/auth/session says signed out")
	}
	// Stored hashed only.
	var n int
	e.d.DB.QueryRow(`SELECT COUNT(*) FROM admin_sessions WHERE token_hash=?`, c.Value).Scan(&n)
	if n != 0 {
		t.Fatal("raw cookie value stored")
	}
}

func requestWith(c *http.Cookie) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	return r
}

func TestRememberLifetime(t *testing.T) {
	for _, tc := range []struct {
		remember bool
		life     time.Duration
	}{{false, 12 * time.Hour}, {true, 30 * 24 * time.Hour}} {
		e := newEnv(t)
		start := e.clk.Now()
		c := e.enrolAndLogin(tc.remember)
		var exp int64
		e.d.DB.QueryRow(`SELECT expires_at FROM admin_sessions ORDER BY created_at DESC, rowid DESC LIMIT 1`).Scan(&exp)
		if exp != start.Add(tc.life).Unix() || c.MaxAge != int(tc.life.Seconds()) {
			t.Fatalf("remember=%v expires %d (want %d) maxAge %d", tc.remember, exp, start.Add(tc.life).Unix(), c.MaxAge)
		}
		// Absolute: using it later does not move the expiry.
		e.clk.Add(tc.life - time.Hour)
		if ok, _ := Identify(e.d, requestWith(c)); !ok {
			t.Fatal("expired too early")
		}
		var exp2 int64
		e.d.DB.QueryRow(`SELECT expires_at FROM admin_sessions ORDER BY created_at DESC, rowid DESC LIMIT 1`).Scan(&exp2)
		if exp2 != exp {
			t.Fatal("use extended the session")
		}
		e.clk.Add(time.Hour)
		if ok, _ := Identify(e.d, requestWith(c)); ok {
			t.Fatal("still valid after the absolute expiry")
		}
	}
}

func TestChallengeSingleUseAndExpiry(t *testing.T) {
	e := newEnv(t)
	e.enrol(e.invite())
	begin, opts := e.loginBegin()
	_ = begin
	resp := virtualwebauthn.CreateAssertionResponse(e.rp, e.auth, e.cred, *opts)
	body := map[string]any{"credential": json.RawMessage(resp)}
	if w := e.do("POST", "/auth/login/finish", body); w.Code != 200 {
		t.Fatalf("first finish: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/auth/login/finish", body); w.Code != 400 {
		t.Fatalf("replay: %d", w.Code)
	}
	_, opts = e.loginBegin()
	resp = virtualwebauthn.CreateAssertionResponse(e.rp, e.auth, e.cred, *opts)
	e.clk.Add(5*time.Minute + time.Second)
	if w := e.do("POST", "/auth/login/finish", map[string]any{"credential": json.RawMessage(resp)}); w.Code != 400 {
		t.Fatalf("expired challenge: %d", w.Code)
	}
}

func TestSignCounterRegressionRejected(t *testing.T) {
	e := newEnv(t)
	e.enrol(e.invite())
	if w := e.login(false); w.Code != 200 {
		t.Fatalf("login 1: %d %s", w.Code, w.Body)
	}
	if w := e.login(false); w.Code != 200 {
		t.Fatalf("login 2: %d %s", w.Code, w.Body)
	}
	e.cred.Counter = 1 // a clone replays from a lower counter than the stored one
	w := e.loginNoBump()
	if w.Code != 401 || cookie(w, AdminCookie) != nil {
		t.Fatalf("regressed counter accepted: %d", w.Code)
	}
	var n int
	e.d.DB.QueryRow(`SELECT COUNT(*) FROM audit WHERE action='login.clone_warning'`).Scan(&n)
	if n != 1 {
		t.Fatalf("audit rows %d", n)
	}
}

func (e *env) addPasskey(name string) {
	e.t.Helper()
	tok := e.invite()
	begin := e.do("POST", "/auth/enroll/begin", map[string]any{"token": tok})
	if begin.Code != 200 {
		e.t.Fatalf("begin: %d", begin.Code)
	}
	opts, _ := virtualwebauthn.ParseAttestationOptions(begin.Body.String())
	a, c := virtualwebauthn.NewAuthenticator(), virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	resp := virtualwebauthn.CreateAttestationResponse(e.rp, a, c, *opts)
	if w := e.do("POST", "/auth/enroll/finish", map[string]any{"token": tok, "name": name, "credential": json.RawMessage(resp)}); w.Code != 200 {
		e.t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
}

func TestRemovingLastPasskeyRefused(t *testing.T) {
	e := newEnv(t)
	e.enrolAndLogin(false)
	list, _ := ListPasskeys(context.Background(), e.d)
	if len(list) != 1 {
		t.Fatalf("passkeys %d", len(list))
	}
	if err := RemovePasskey(context.Background(), e.d, list[0].ID); err != ErrLastPasskey {
		t.Fatalf("got %v", err)
	}
	if err := RemovePasskey(context.Background(), e.d, "AAAA"); err != ErrNotFound {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestRemovingPasskeyRevokesSessions(t *testing.T) {
	e := newEnv(t)
	c := e.enrolAndLogin(true)
	e.addPasskey("Spare")
	list, _ := ListPasskeys(context.Background(), e.d)
	if len(list) != 2 {
		t.Fatalf("passkeys %d", len(list))
	}
	if err := RemovePasskey(context.Background(), e.d, list[1].ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Identify(e.d, requestWith(c)); ok {
		t.Fatal("session survived passkey removal")
	}
}

func TestPostWithoutMatchingOriginIs403(t *testing.T) {
	e := newEnv(t)
	if w := e.doWith("POST", "/auth/logout", nil, map[string]string{"Origin": "https://evil.test"}); w.Code != 403 {
		t.Fatalf("evil origin: %d", w.Code)
	}
	// A wrong Origin never falls back to Sec-Fetch-Site.
	if w := e.doWith("POST", "/auth/logout", nil, map[string]string{"Origin": "https://evil.test", "Sec-Fetch-Site": "same-origin"}); w.Code != 403 {
		t.Fatalf("evil origin + same-origin fetch: %d", w.Code)
	}
	if w := e.doWith("POST", "/auth/logout", nil, map[string]string{"Sec-Fetch-Site": "same-origin"}); w.Code != 200 {
		t.Fatalf("same-origin fetch: %d", w.Code)
	}
	if w := e.doWith("POST", "/auth/logout", nil, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != 403 {
		t.Fatalf("cross-site: %d", w.Code)
	}
	if w := e.doWith("POST", "/auth/logout", nil, nil); w.Code != 403 {
		t.Fatalf("no headers: %d", w.Code)
	}
	if w := e.doWith("POST", "/auth/logout", nil, map[string]string{"Origin": origin}); w.Code != 200 {
		t.Fatalf("matching origin: %d", w.Code)
	}
}

func TestLogoutDeletesSession(t *testing.T) {
	e := newEnv(t)
	c := e.enrolAndLogin(false)
	w := e.do("POST", "/auth/logout", nil, c)
	if w.Code != 200 {
		t.Fatalf("logout %d", w.Code)
	}
	if cc := cookie(w, AdminCookie); cc == nil || cc.MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", cc)
	}
	if ok, _ := Identify(e.d, requestWith(c)); ok {
		t.Fatal("session survived logout")
	}
}

func TestAuthRateLimit(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 10; i++ {
		if w := e.do("POST", "/auth/login/begin", map[string]any{}); w.Code != 200 {
			t.Fatalf("request %d: %d", i, w.Code)
		}
	}
	w := e.do("POST", "/auth/login/begin", map[string]any{})
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("11th: %d retry-after %q", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestSecurityHeadersPresent(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/v/login.html", "/enroll", "/v/assets/css/tokens.css", "/auth/session"} {
		w := e.do("GET", p, nil)
		h := w.Header()
		if w.Code != 200 {
			t.Fatalf("%s: %d", p, w.Code)
		}
		if !strings.Contains(h.Get("Strict-Transport-Security"), "max-age=31536000") || h.Get("Content-Security-Policy") != "default-src 'self'" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s headers: %v", p, h)
		}
	}
}

func TestRequireAdmin(t *testing.T) {
	e := newEnv(t)
	c := e.enrolAndLogin(false)
	h := RequireAdmin(e.d)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("in")) }))
	run := func(method, path string, ck *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if ck != nil {
			r.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := run("GET", "/admin", c); w.Code != 200 {
		t.Fatalf("signed in: %d", w.Code)
	}
	if w := run("GET", "/admin", nil); w.Code != 302 || !strings.HasPrefix(w.Header().Get("Location"), "/v/login.html?next=%2Fadmin") {
		t.Fatalf("page: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := run("GET", "/api/admin/grant", nil); w.Code != 401 {
		t.Fatalf("api: %d", w.Code)
	}
	if w := run("POST", "/admin", nil); w.Code != 401 {
		t.Fatalf("post: %d", w.Code)
	}
}

func TestFailedLoginBackoff(t *testing.T) {
	e := newEnv(t)
	e.enrol(e.invite())
	other := virtualwebauthn.NewAuthenticator()
	otherCred := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	other.AddCredential(otherCred)
	ip := "203.0.113.7"
	_, opts := e.loginBegin()
	resp := virtualwebauthn.CreateAssertionResponse(e.rp, other, otherCred, *opts)
	if c := e.do("POST", "/auth/login/finish", map[string]any{"credential": json.RawMessage(resp)}).Code; c != 401 {
		t.Fatalf("unknown passkey: %d", c)
	}
	for i := 1; i < 5; i++ { // the HTTP path counted one; four more make five
		if e.svc.failWait(ip) != 0 {
			t.Fatalf("waiting after only %d failures", i)
		}
		e.svc.noteFail(ip)
	}
	if w := e.do("POST", "/auth/login/begin", map[string]any{}); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("begin during back-off: %d", w.Code)
	}
	first := e.svc.failWait(ip)
	if first <= 0 {
		t.Fatal("no wait after five failures")
	}
	// The next failure doubles it.
	e.svc.noteFail(ip)
	if second := e.svc.failWait(ip); second < first+first/2 {
		t.Fatalf("wait did not grow: %v then %v", first, second)
	}
	e.clk.Add(time.Hour)
	if e.svc.failWait(ip) != 0 {
		t.Fatal("wait never ends")
	}
}

func TestNewSessionNotifiesPC(t *testing.T) {
	e := newEnv(t)
	e.enrolAndLogin(false)
	select {
	case op := <-e.tun.ch:
		if op != "admin.session.started" {
			t.Fatalf("op %q", op)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notification")
	}
}

func TestRPCHandlers(t *testing.T) {
	e := newEnv(t)
	e.enrolAndLogin(false)
	h := RPCHandlers(e.d)
	ctx := context.Background()
	out, err := h["passkeys.list"](ctx, nil)
	if err != nil || len(out.([]PasskeyInfo)) != 1 {
		t.Fatalf("list: %v %v", out, err)
	}
	id := out.([]PasskeyInfo)[0].ID
	if _, err := h["passkeys.remove"](ctx, json.RawMessage(`{"id":"`+id+`"}`)); err != ErrLastPasskey {
		t.Fatalf("remove last: %v", err)
	}
	res, err := h["enroll.create"](ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	url := res.(map[string]string)["url"]
	if !strings.HasPrefix(url, origin+"/enroll#") || len(url) < len(origin)+len("/enroll#")+20 {
		t.Fatalf("url %q", url)
	}
	tok := strings.TrimPrefix(url, origin+"/enroll#")
	if !(&Service{d: e.d}).tokenValid(tok) {
		t.Fatal("token from RPC not valid")
	}
	var raw int
	e.d.DB.QueryRow(`SELECT COUNT(*) FROM enroll_tokens WHERE token_hash=?`, tok).Scan(&raw)
	if raw != 0 {
		t.Fatal("raw enrol token stored")
	}
}

func TestClientIPTrustsForwardedOnlyBehindLocalProxy(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.9:1"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := ClientIP("proxy", r); got != "203.0.113.9" {
		t.Fatalf("remote peer spoofed XFF: %s", got)
	}
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("X-Forwarded-For", "9.9.9.9, 198.51.100.4")
	if got := ClientIP("proxy", r); got != "198.51.100.4" {
		t.Fatalf("proxy: %s", got)
	}
	if got := ClientIP("dev", r); got != "127.0.0.1" {
		t.Fatalf("non-proxy mode: %s", got)
	}
}

func TestRevokeAllSessions(t *testing.T) {
	e := newEnv(t)
	c := e.enrolAndLogin(true)
	n, err := RevokeAllSessions(context.Background(), e.d)
	if err != nil || n != 2 { // one from enrolment, one from login
		t.Fatalf("%d %v", n, err)
	}
	if ok, _ := Identify(e.d, requestWith(c)); ok {
		t.Fatal("session survived revoke --all")
	}
}

func TestTunnelHooksWired(t *testing.T) {
	e := newEnv(t)
	post := httptest.NewRequest("POST", "/api/admin/x", nil)
	post.Header.Set("Origin", "https://evil.test")
	if tunnel.CheckOrigin(post) {
		t.Fatal("evil origin passed the tunnel CSRF hook")
	}
	post.Header.Set("Origin", origin)
	if !tunnel.CheckOrigin(post) {
		t.Fatal("own origin refused")
	}
	url, err := tunnel.EnrolHook(context.Background())
	if err != nil || !strings.HasPrefix(url, origin+"/enroll#") {
		t.Fatalf("enrol hook: %q %v", url, err)
	}
	var src string
	e.d.DB.QueryRow(`SELECT source FROM enroll_tokens ORDER BY created_at DESC, rowid DESC LIMIT 1`).Scan(&src)
	if src != "pc" {
		t.Fatalf("source %q", src)
	}
	c := e.enrolAndLogin(false)
	if !e.svc.AdminSession(requestWith(c)) || e.svc.AdminSession(httptest.NewRequest("GET", "/", nil)) {
		t.Fatal("AdminSession wrong")
	}
}

func TestDevicesHooksWired(t *testing.T) {
	e := newEnv(t)
	c := e.enrolAndLogin(false)
	if !devices.AdminSession(requestWith(c)) || devices.AdminSession(httptest.NewRequest("GET", "/", nil)) {
		t.Fatal("devices.AdminSession not wired")
	}
	h := devices.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	r := httptest.NewRequest("GET", "/api/vps/devices", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("anon: %d", w.Code)
	}
	r.AddCookie(c)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("admin: %d", w.Code)
	}
}
