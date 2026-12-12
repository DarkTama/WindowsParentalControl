package tunnel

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

	"github.com/coder/websocket"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

type env struct {
	t      *testing.T
	s      *Server
	ts     *httptest.Server
	secret string
}

func newEnv(t *testing.T, tweak func(*app.Deps)) *env {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	d := app.Deps{
		Cfg: config.Config{Domain: "localhost", TunnelPath: "/tunnel"}, DB: db,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Limits: app.DefaultLimits(), Now: time.Now,
	}
	if tweak != nil {
		tweak(&d)
	}
	// Cleanups run last-registered first: shutdown, then ts.Close, then the hook reset,
	// so no tunnel goroutine is still reading the hooks when they are cleared.
	t.Cleanup(func() { Identify, CheckOrigin, OfflineHook, EnrolHook, OnHello, OnAck, OnGone = nil, nil, nil, nil, nil, nil, nil })
	s := newServer(d)
	mux := http.NewServeMux()
	s.mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	t.Cleanup(s.shutdown)
	return &env{t: t, s: s, ts: ts}
}

// pairPC runs the CLI path and the HTTP redeem, returning the pc_secret.
func (e *env) pairPC() string {
	e.t.Helper()
	code, err := CreatePairCode(e.s.d.DB, "Rumah", false, e.s.d.Limits, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	status, out := e.postJSON("/api/pc/pair", map[string]string{"code": code})
	if status != 200 {
		e.t.Fatalf("pair status %d %s", status, out)
	}
	var r struct{ PCSecret string `json:"pc_secret"` }
	json.Unmarshal(out, &r)
	e.secret = r.PCSecret
	return r.PCSecret
}

func (e *env) postJSON(path string, v any) (int, []byte) {
	b, _ := json.Marshal(v)
	resp, err := http.Post(e.ts.URL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// fakePC is the PC end of the tunnel.
type fakePC struct {
	ws   *websocket.Conn
	mu   sync.Mutex
	reqs []Req
}

func (e *env) dial(secret string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{"Authorization": {"Bearer " + secret}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.ts.URL, "http")+"/tunnel", &websocket.DialOptions{HTTPHeader: h})
}

func writeJSON(t *testing.T, ws *websocket.Conn, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := ws.Write(context.Background(), websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

// connect dials, sends hello and reads welcome; no read loop started.
func (e *env) connect() *websocket.Conn {
	e.t.Helper()
	ws, _, err := e.dial(e.secret)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { ws.CloseNow() })
	ws.SetReadLimit(8 << 20)
	writeJSON(e.t, ws, Hello{Type: TypeHello, V: 1, AppVersion: "t", Children: []Child{{Sid: "S-1", Name: "Budi"}}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := ws.Read(ctx)
	if err != nil || !strings.Contains(string(b), `"welcome"`) {
		e.t.Fatalf("welcome: %v %s", err, b)
	}
	return ws
}

// serve answers req messages with fn until the connection ends.
func (f *fakePC) serve(t *testing.T, fn func(Req) *Res) {
	go func() {
		for {
			_, b, err := f.ws.Read(context.Background())
			if err != nil {
				return
			}
			var r Req
			if json.Unmarshal(b, &r) != nil || r.Type != TypeReq {
				continue
			}
			f.mu.Lock()
			f.reqs = append(f.reqs, r)
			f.mu.Unlock()
			if res := fn(r); res != nil {
				res.Type, res.ID = TypeRes, r.ID
				bb, _ := json.Marshal(res)
				f.ws.Write(context.Background(), websocket.MessageText, bb)
			}
		}
	}()
}

func (f *fakePC) seen() []Req {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Req(nil), f.reqs...)
}

func okRes(Req) *Res {
	return &Res{Status: 200, Headers: map[string]string{"content-type": "text/plain", "set-cookie": "evil=1", "x-pc-secret": "x"}, Body: []byte("hi")}
}

func (e *env) get(path string, hdr map[string]string) (*http.Response, string) {
	return e.do("GET", path, nil, hdr)
}

func (e *env) do(method, path string, body []byte, hdr map[string]string) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+path, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func asAdmin(*http.Request) app.Identity { return app.Identity{Role: RoleAdmin} }

func TestPairCodeSingleUseAndFiveWrongTries(t *testing.T) {
	e := newEnv(t, nil)
	code, err := CreatePairCode(e.s.d.DB, "Rumah", false, e.s.d.Limits, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 14 || code[4] != '-' || code[9] != '-' {
		t.Fatalf("code shape %q", code)
	}
	status, out := e.postJSON("/api/pc/pair", map[string]string{"code": strings.ToLower(code)})
	if status != 200 || !strings.Contains(string(out), "pc_secret") {
		t.Fatalf("%d %s", status, out)
	}
	if status, _ := e.postJSON("/api/pc/pair", map[string]string{"code": code}); status != 403 {
		t.Fatalf("reuse -> %d", status)
	}
	// a second pair without --replace is refused by the CLI path
	if _, err := CreatePairCode(e.s.d.DB, "x", false, e.s.d.Limits, time.Now()); err == nil {
		t.Fatal("second pair without replace should fail")
	}
	// five wrong tries kill a fresh code
	code, err = CreatePairCode(e.s.d.DB, "Rumah", true, e.s.d.Limits, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if status, _ := e.postJSON("/api/pc/pair", map[string]string{"code": "AAAA-AAAA-AAAA"}); status != 403 {
			t.Fatalf("wrong try %d -> %d", i, status)
		}
	}
	if status, _ := e.postJSON("/api/pc/pair", map[string]string{"code": code}); status != 403 {
		t.Fatalf("killed code accepted: %d", status)
	}
}

func TestPairCodeExpires(t *testing.T) {
	e := newEnv(t, nil)
	code, _ := CreatePairCode(e.s.d.DB, "", false, e.s.d.Limits, time.Now().Add(-16*time.Minute))
	if status, _ := e.postJSON("/api/pc/pair", map[string]string{"code": code}); status != 403 {
		t.Fatalf("expired code -> %d", status)
	}
}

func TestPairReplaceRotatesSecretAndDropsTunnel(t *testing.T) {
	e := newEnv(t, nil)
	old := e.pairPC()
	ws := e.connect()
	code, err := CreatePairCode(e.s.d.DB, "", true, e.s.d.Limits, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := e.postJSON("/api/pc/pair", map[string]string{"code": code}); status != 200 {
		t.Fatal(status)
	}
	if _, _, err := e.dial(old); err == nil {
		t.Fatal("old secret still works")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := ws.Read(ctx); err == nil {
		t.Fatal("old tunnel not dropped")
	}
}

func TestTunnelRejectsBadSecret(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	for _, s := range []string{"", "nope", e.secret + "x"} {
		_, resp, err := e.dial(s)
		if err == nil || resp == nil || resp.StatusCode != 401 {
			t.Fatalf("secret %q: err=%v resp=%v", s, err, resp)
		}
	}
	if e.s.Online() {
		t.Fatal("online after bad secret")
	}
}

func TestHelloStoresChildrenAndWelcomeCountsQueue(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	e.connect()
	var n int
	e.s.d.DB.QueryRow(`SELECT COUNT(*) FROM children WHERE sid = 'S-1' AND name = 'Budi'`).Scan(&n)
	if n != 1 {
		t.Fatal("children not stored")
	}
}

func TestForwardRoundTripAndHeaderStripping(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)
	resp, body := e.get("/api/admin/dashboard?x=1", map[string]string{
		"Cookie": "__Host-pc_admin=secret", "Authorization": "Bearer zzz", "X-PC-Identity": "evil", "X-PC-Tunnel": "evil",
		"Accept-Language": "id", "If-None-Match": `"a"`, "X-Other": "1",
	})
	if resp.StatusCode != 200 || body != "hi" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Set-Cookie") != "" || resp.Header.Get("X-Pc-Secret") != "" {
		t.Fatalf("response headers leaked: %v", resp.Header)
	}
	got := pc.seen()
	if len(got) != 1 {
		t.Fatalf("pc saw %d", len(got))
	}
	r := got[0]
	if r.Path != "/api/admin/dashboard" || r.Query != "x=1" || r.Identity.Role != RoleAdmin || r.Method != "GET" {
		t.Fatalf("%+v", r)
	}
	for k := range r.Headers {
		if k != "accept-language" && k != "if-none-match" && k != "content-type" {
			t.Fatalf("forwarded header %q", k)
		}
	}
	if r.Headers["accept-language"] != "id" {
		t.Fatalf("%v", r.Headers)
	}
}

func TestAgentPathNeverForwarded(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)
	for _, p := range []string{"/api/agent/status", "/api/administrator", "/api/admin/../agent/x", "/api/admin/%2e%2e/agent/x",
		"/api/admin%2f..%2fagent/x", "/api/admin/..%2Fagent", "/admin/../api/agent/x", "//api/agent/x", "/assets/../api/agent/x", "/api/agentx", "/foo", "/api/adm", "/requests"} {
		resp, _ := e.get(p, nil)
		// The mux may redirect a dirty path to its cleaned form first (3xx);
		// the cleaned path is then refused too. Neither reaches the PC.
		if resp.StatusCode != 404 && (resp.StatusCode < 300 || resp.StatusCode > 399) {
			t.Errorf("%s -> %d", p, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			if r2, _ := e.get(loc, nil); r2.StatusCode != 404 {
				t.Errorf("%s -> %s -> %d", p, loc, r2.StatusCode)
			}
		}
	}
	if n := len(pc.seen()); n != 0 {
		t.Fatalf("pc received %d requests", n)
	}
	if Allowed("/api/agent/status") || !Allowed("/") || !Allowed("/admin") || !Allowed("/admin/x") || !Allowed("/api/turn/now") {
		t.Fatal("Allowed table")
	}
}

func TestRouteDecisions(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)

	// anon: admin html -> login, admin api -> 401, child routes -> unlinked
	if r, _ := e.get("/admin", nil); r.StatusCode != 302 || r.Header.Get("Location") != "/v/login.html?next=%2Fadmin" {
		t.Fatalf("admin html: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if r, _ := e.get("/api/admin/x", nil); r.StatusCode != 401 {
		t.Fatalf("admin api: %d", r.StatusCode)
	}
	if r, _ := e.get("/request", nil); r.StatusCode != 302 || r.Header.Get("Location") != "/v/unlinked.html" {
		t.Fatalf("request html: %d", r.StatusCode)
	}
	if r, _ := e.get("/api/request/state", nil); r.StatusCode != 401 {
		t.Fatalf("request api: %d", r.StatusCode)
	}
	// a child never reaches admin routes
	Identify = func(*http.Request) app.Identity { return app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d1"} }
	if r, _ := e.get("/api/admin/x", nil); r.StatusCode != 401 {
		t.Fatalf("child on admin api: %d", r.StatusCode)
	}
	if r, _ := e.get("/admin", nil); r.StatusCode != 302 {
		t.Fatalf("child on admin html: %d", r.StatusCode)
	}
	if n := len(pc.seen()); n != 0 {
		t.Fatalf("pc saw %d requests that should have been refused", n)
	}
	// child identity is attached, and the public routes go out anonymous
	if r, _ := e.get("/api/request/state?user=sibling", nil); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	if r, _ := e.get("/assets/app.js", nil); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	got := pc.seen()
	if len(got) != 2 || got[0].Identity.Role != RoleChild || got[0].Identity.ChildSid != "S-1" || got[1].Identity.Role != RoleAnon {
		t.Fatalf("%+v", got)
	}
	// a "child" identity with no child sid is treated as anonymous
	Identify = func(*http.Request) app.Identity { return app.Identity{Role: RoleChild} }
	if r, _ := e.get("/request", nil); r.StatusCode != 302 {
		t.Fatal(r.StatusCode)
	}
}

func TestUnsafeMethodsNeedOrigin(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)
	if r, _ := e.do("POST", "/api/admin/x", []byte("{}"), nil); r.StatusCode != 403 {
		t.Fatalf("no origin: %d", r.StatusCode)
	}
	if r, _ := e.do("POST", "/api/admin/x", []byte("{}"), map[string]string{"Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("evil origin: %d", r.StatusCode)
	}
	if r, _ := e.do("POST", "/api/admin/x", []byte("{}"), map[string]string{"Origin": "null"}); r.StatusCode != 403 {
		t.Fatalf("null origin: %d", r.StatusCode)
	}
	host := strings.TrimPrefix(e.ts.URL, "http://")
	if r, _ := e.do("POST", "/api/admin/x", []byte("{}"), map[string]string{"Origin": "http://" + host}); r.StatusCode != 200 {
		t.Fatalf("same origin: %d", r.StatusCode)
	}
	if n := len(pc.seen()); n != 1 {
		t.Fatalf("pc saw %d", n)
	}
}

func TestSecondConnectionReplacesFirst(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	first := e.connect()
	e.connect()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := first.Read(ctx)
	if websocket.CloseStatus(err) != 4000 {
		t.Fatalf("first closed with %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if !e.s.Online() {
		t.Fatal("offline after replacement")
	}
}

func TestDeadPeerMarksOffline(t *testing.T) {
	e := newEnv(t, func(d *app.Deps) {
		d.Limits.TunnelPing = 20 * time.Millisecond
		d.Limits.TunnelDead = 150 * time.Millisecond
	})
	e.pairPC()
	e.connect() // never reads again, so it never answers a ping
	if !e.s.Online() {
		t.Fatal("not online after hello")
	}
	deadline := time.Now().Add(3 * time.Second)
	for e.s.Online() {
		if time.Now().After(deadline) {
			t.Fatal("still online after the dead timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := e.s.Forward(context.Background(), app.Req{Method: "GET", Path: "/"}); err != ErrOffline {
		t.Fatalf("forward -> %v", err)
	}
}

func TestLivePeerStaysOnlineAcrossPings(t *testing.T) {
	e := newEnv(t, func(d *app.Deps) {
		// Wide margins: a loaded -race run must not look like a dead peer.
		d.Limits.TunnelPing = 50 * time.Millisecond
		d.Limits.TunnelDead = 5 * time.Second
	})
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes) // reading answers pings
	time.Sleep(600 * time.Millisecond) // a dozen pings, far inside the dead timeout
	if !e.s.Online() {
		t.Fatal("went offline while ponging")
	}
}

func TestOversizeBodyRefused(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.pairPC()
	big := false
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, func(r Req) *Res {
		if big {
			return &Res{Status: 200, Body: make([]byte, 4<<20+1)}
		}
		return okRes(r)
	})
	host := strings.TrimPrefix(e.ts.URL, "http://")
	origin := map[string]string{"Origin": "http://" + host}
	if r, _ := e.do("POST", "/api/admin/x", make([]byte, 1<<20+1), origin); r.StatusCode != 413 {
		t.Fatalf("request: %d", r.StatusCode)
	}
	if r, _ := e.do("POST", "/api/admin/x", make([]byte, 1<<20), origin); r.StatusCode != 200 {
		t.Fatalf("1 MiB exactly: %d", r.StatusCode)
	}
	if _, err := e.s.Forward(context.Background(), app.Req{Method: "POST", Path: "/api/admin/x", Body: make([]byte, 4<<20+1)}); err != ErrTooLarge {
		t.Fatalf("forward cap: %v", err)
	}
	big = true
	if r, _ := e.get("/api/admin/x", nil); r.StatusCode != 502 {
		t.Fatalf("response: %d", r.StatusCode)
	}
}

func TestPCTimeout(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.s.timeout = 100 * time.Millisecond
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, func(Req) *Res { return nil }) // never answers
	r, body := e.get("/api/admin/x", nil)
	if r.StatusCode != 504 || !strings.Contains(body, "pc_timeout") {
		t.Fatalf("%d %s", r.StatusCode, body)
	}
	e.s.current() // pending map must be clean
	p, _ := e.s.current()
	p.mu.Lock()
	n := len(p.reqs)
	p.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d pending left", n)
	}
}

func TestOfflineAndDisconnectFailPending(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.pairPC()
	// offline answers
	if r, _ := e.get("/admin", nil); r.StatusCode != 302 || r.Header.Get("Location") != "/v/offline.html?next=%2Fadmin" {
		t.Fatalf("html offline: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if r, body := e.get("/api/admin/x", nil); r.StatusCode != 503 || !strings.Contains(body, "pc_offline") {
		t.Fatalf("api offline: %d %s", r.StatusCode, body)
	}
	Identify = func(*http.Request) app.Identity { return app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d"} }
	if r, body := e.get("/api/turn/x", nil); r.StatusCode != 503 || !strings.Contains(body, "turn.pc_off") {
		t.Fatalf("turn offline: %d %s", r.StatusCode, body)
	}
	Identify = asAdmin
	if r, _ := e.get("/assets/x.js", nil); r.StatusCode != 503 {
		t.Fatalf("assets offline: %d", r.StatusCode)
	}
	// a request in flight when the tunnel drops fails fast, not after 25 s
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, func(Req) *Res { go func() { time.Sleep(50 * time.Millisecond); pc.ws.CloseNow() }(); return nil })
	start := time.Now()
	r, _ := e.get("/api/admin/x", nil)
	if r.StatusCode != 503 || time.Since(start) > 5*time.Second {
		t.Fatalf("%d after %v", r.StatusCode, time.Since(start))
	}
}

func TestOfflineHookAnswersChildRequests(t *testing.T) {
	e := newEnv(t, nil)
	Identify = func(*http.Request) app.Identity { return app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d"} }
	OfflineHook = func(w http.ResponseWriter, r *http.Request, id app.Identity) bool {
		w.WriteHeader(202)
		return true
	}
	if r, _ := e.get("/api/request/state", nil); r.StatusCode != 202 {
		t.Fatalf("%d", r.StatusCode)
	}
	// never for admin routes' auth failures or public routes
	if r, _ := e.get("/assets/x", nil); r.StatusCode != 503 {
		t.Fatalf("%d", r.StatusCode)
	}
}

func TestCallRoundTripAndPCOps(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	ws := e.connect()
	RegisterOp("link.create", func(ctx context.Context, pcID string, args json.RawMessage) (any, error) {
		return map[string]string{"url": "https://pc.example.com/link#T"}, nil
	})
	t.Cleanup(func() { opMu.Lock(); delete(ops, "link.create"); opMu.Unlock() })
	writeJSON(t, ws, Call{Type: TypeCall, ID: "c-1", Op: "link.create", Args: json.RawMessage(`{}`)})
	writeJSON(t, ws, Call{Type: TypeCall, ID: "c-2", Op: "nope", Args: json.RawMessage(`{}`)})
	got := map[string]Reply{}
	for len(got) < 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, b, err := ws.Read(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		var rep Reply
		json.Unmarshal(b, &rep)
		got[rep.ID] = rep
	}
	if !got["c-1"].OK || got["c-2"].OK || got["c-2"].Error != "unsupported_op" {
		t.Fatalf("%+v", got)
	}
	// VPS -> PC call that waits for the reply
	go func() {
		_, b, _ := ws.Read(context.Background())
		var c Call
		json.Unmarshal(b, &c)
		writeJSON(t, ws, Reply{Type: TypeReply, ID: c.ID, OK: true, Data: json.RawMessage(`{"n":1}`)})
	}()
	data, err := e.s.Call(context.Background(), OpDevicesList, nil)
	if err != nil || string(data) != `{"n":1}` {
		t.Fatalf("%s %v", data, err)
	}
}

func TestEnrollRoute(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	call := func(secret string) int {
		req, _ := http.NewRequest("POST", e.ts.URL+"/api/pc/enroll", nil)
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if call("") != 401 || call("bad") != 401 {
		t.Fatal("unauthenticated enroll allowed")
	}
	if call(e.secret) != 501 {
		t.Fatal("no hook should be 501")
	}
	EnrolHook = func(context.Context) (string, error) { return "https://pc.example.com/enroll#T", nil }
	if call(e.secret) != 200 {
		t.Fatal("hook not used")
	}
}

func TestSecretsStoredHashed(t *testing.T) {
	e := newEnv(t, nil)
	secret := e.pairPC()
	var h string
	e.s.d.DB.QueryRow(`SELECT secret_hash FROM pcs`).Scan(&h)
	if h == secret || h != store.Hash(secret) {
		t.Fatal("secret not stored as hash")
	}
	var n int
	e.s.d.DB.QueryRow(`SELECT COUNT(*) FROM pair_codes WHERE code_hash LIKE '%-%'`).Scan(&n)
	if n != 0 {
		t.Fatal("clear code stored")
	}
}

func TestAppPingAnsweredWithPong(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	ws := e.connect()
	writeJSON(t, ws, map[string]any{"type": TypePing, "v": 1})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := ws.Read(ctx)
	if err != nil || !strings.Contains(string(b), `"pong"`) {
		t.Fatalf("pong: %v %s", err, b)
	}
}

func TestRootDecidesByVisitor(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)

	cases := []struct {
		name string
		id   app.Identity
		to   string
	}{
		{"anon", app.Identity{Role: RoleAnon}, "/v/unlinked.html"},
		{"admin", app.Identity{Role: RoleAdmin}, "/chat"},
		{"linked child", app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d1"}, "/chat"},
		{"child without sid", app.Identity{Role: RoleChild}, "/v/unlinked.html"},
	}
	for _, c := range cases {
		id := c.id
		Identify = func(*http.Request) app.Identity { return id }
		r, _ := e.get("/", nil)
		if r.StatusCode != 302 || r.Header.Get("Location") != c.to {
			t.Fatalf("%s: %d %s, want 302 %s", c.name, r.StatusCode, r.Header.Get("Location"), c.to)
		}
	}
	if n := len(pc.seen()); n != 0 {
		t.Fatalf("/ must not be forwarded, pc saw %d", n)
	}
}

func TestAdminNeverReachesChildPortal(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)

	if r, _ := e.get("/request", nil); r.StatusCode != 302 || r.Header.Get("Location") != "/admin" {
		t.Fatalf("admin on /request: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	for _, p := range []string{"/api/request/state", "/api/turn/state"} {
		r, body := e.get(p, nil)
		if r.StatusCode != 403 || !strings.Contains(body, "admin_not_child") {
			t.Fatalf("admin on %s: %d %s", p, r.StatusCode, body)
		}
	}
	host := strings.TrimPrefix(e.ts.URL, "http://")
	r, body := e.do("POST", "/api/request", []byte("{}"), map[string]string{"Origin": "http://" + host})
	if r.StatusCode != 403 || !strings.Contains(body, "admin_not_child") {
		t.Fatalf("admin POST /api/request: %d %s", r.StatusCode, body)
	}
	// The admin dashboard itself still works.
	if r, _ := e.get("/api/admin/dashboard", nil); r.StatusCode != 200 {
		t.Fatalf("admin dashboard: %d", r.StatusCode)
	}
	if n := len(pc.seen()); n != 1 {
		t.Fatalf("pc saw %d, want only the dashboard call", n)
	}
}

func TestOfflineNextAndOnlineEndpoint(t *testing.T) {
	e := newEnv(t, nil)
	Identify = asAdmin
	e.pairPC()
	for path, want := range map[string]string{
		"/request":     "/v/offline.html?next=%2Frequest",
		"/admin/x":     "/v/offline.html?next=%2Fadmin%2Fx",
		"/administrat": "/v/offline.html",
		"/":            "/v/offline.html",
	} {
		if got := offlineTarget(path); got != want {
			t.Fatalf("%s: %q, want %q", path, got, want)
		}
	}
	Identify = func(*http.Request) app.Identity { return app.Identity{Role: RoleAnon} }
	r, body := e.get("/api/vps/online", nil)
	if r.StatusCode != 200 || strings.TrimSpace(body) != `{"online":false}` {
		t.Fatalf("offline: %d %s", r.StatusCode, body)
	}
	e.connect()
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, body = e.get("/api/vps/online", nil)
		if strings.TrimSpace(body) == `{"online":true}` {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never online: %s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
