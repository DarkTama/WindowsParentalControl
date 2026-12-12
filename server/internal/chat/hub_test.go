package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/darktama/parentalcontrol/server/internal/push"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

type hubRig struct {
	t      *testing.T
	db     *store.DB
	core   *Core
	hub    *Hub
	mux    *http.ServeMux
	ts     *httptest.Server
	now    atomic.Int64
	admin  Person
	a, b   Person
	family int64
	dirA   int64
	dirB   int64
	kids   int64
}

func newHubRig(t *testing.T, tweak func(*Env)) *hubRig {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	r := &hubRig{t: t, db: db}
	r.now.Store(1_800_000_000)

	mux := http.NewServeMux()
	env := &Env{
		DB:     db,
		Now:    func() time.Time { return time.Unix(0, r.now.Load()*int64(time.Second)) },
		Limits: DefaultLimits(),
		Authenticate: func(req *http.Request) (Principal, bool) {
			id, err := strconv.ParseInt(req.Header.Get("X-Person"), 10, 64)
			if err != nil || id <= 0 {
				return Principal{}, false
			}
			var role string
			if db.QueryRow(`SELECT role FROM chat_person WHERE id=?`, id).Scan(&role) != nil {
				return Principal{}, false
			}
			return Principal{
				PersonID:     id,
				Role:         role,
				Method:       "test",
				CredentialID: req.Header.Get("X-Cred"),
			}, true
		},
	}
	if tweak != nil {
		tweak(env)
	}
	r.core = Register(mux, env)
	r.hub = r.core.Hub()
	r.mux = mux

	wrapped := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if ip := req.Header.Get("X-Test-IP"); ip != "" {
			req.RemoteAddr = ip + ":12345"
		}
		mux.ServeHTTP(w, req)
	})
	r.ts = httptest.NewServer(wrapped)
	t.Cleanup(func() {
		r.hub.Close()
		r.ts.Close()
	})

	ctx := context.Background()
	r.admin = mustPerson(t, r.core, "admin", "", "Admin")
	r.a = mustPerson(t, r.core, "member", "a", "Ayu")
	r.b = mustPerson(t, r.core, "member", "b", "Budi")
	r.family, _ = r.core.EnsureGroup(ctx, "family", "", []int64{r.admin.ID, r.a.ID, r.b.ID})
	r.dirA, _ = r.core.EnsureDirect(ctx, r.admin.ID, r.a.ID)
	r.dirB, _ = r.core.EnsureDirect(ctx, r.admin.ID, r.b.ID)
	r.kids, _ = r.core.EnsureDirect(ctx, r.a.ID, r.b.ID)
	if err := r.core.AddObserver(ctx, r.kids, r.admin.ID); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *hubRig) wsURL() string {
	return "ws" + strings.TrimPrefix(r.ts.URL, "http") + "/ws/chat"
}

func (r *hubRig) dialRaw(headers http.Header) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, r.wsURL(), &websocket.DialOptions{HTTPHeader: headers})
}

type testConn struct {
	t      *testing.T
	ws     *websocket.Conn
	frames chan map[string]any
	closed chan struct{}
}

func (r *hubRig) dialAs(personID int64, cred string) (*testConn, map[string]any) {
	r.t.Helper()
	h := http.Header{
		"Origin":   {r.ts.URL},
		"X-Person": {strconv.FormatInt(personID, 10)},
	}
	if cred != "" {
		h.Set("X-Cred", cred)
	}
	ws, resp, err := r.dialRaw(h)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		r.t.Fatalf("dial person %d (status %d): %v", personID, code, err)
	}
	ws.SetReadLimit(64 << 10)
	tc := &testConn{
		t:      r.t,
		ws:     ws,
		frames: make(chan map[string]any, 256),
		closed: make(chan struct{}),
	}
	r.t.Cleanup(func() {
		_ = ws.CloseNow()
		<-tc.closed
	})
	go func() {
		defer close(tc.closed)
		for {
			_, data, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(data, &m) == nil {
				tc.frames <- m
			}
		}
	}()
	ready := tc.read()
	if ready["t"] != "ready" {
		r.t.Fatalf("expected ready frame, got %v", ready)
	}
	return tc, ready
}

func (tc *testConn) write(v any) {
	tc.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		tc.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := tc.ws.Write(ctx, websocket.MessageText, b); err != nil {
		tc.t.Fatal(err)
	}
}

func (tc *testConn) read() map[string]any {
	tc.t.Helper()
	select {
	case m := <-tc.frames:
		return m
	case <-tc.closed:
		tc.t.Fatal("socket closed unexpectedly while waiting for frame")
		return nil
	case <-time.After(5 * time.Second):
		tc.t.Fatal("timed out waiting for frame")
		return nil
	}
}

func (tc *testConn) expectNone(wait time.Duration) {
	tc.t.Helper()
	select {
	case m := <-tc.frames:
		tc.t.Fatalf("unexpected frame: %v", m)
	case <-time.After(wait):
	}
}

func (tc *testConn) expectClosed() {
	tc.t.Helper()
	select {
	case <-tc.closed:
	case <-time.After(3 * time.Second):
		tc.t.Fatal("expected socket to close")
	}
}

func (r *hubRig) restDo(as int64, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if as > 0 {
		req.Header.Set("X-Person", strconv.FormatInt(as, 10))
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", "http://"+req.Host)
	}
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req)
	return w
}

func TestUpgradeRefusesForeignOriginAndAnonymous(t *testing.T) {
	r := newHubRig(t, nil)

	// Missing Origin -> 403
	if _, resp, err := r.dialRaw(http.Header{"X-Person": {strconv.FormatInt(r.a.ID, 10)}}); err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("missing origin: err=%v resp=%v", err, resp)
	}
	// Foreign Origin -> 403
	if _, resp, err := r.dialRaw(http.Header{"Origin": {"https://evil.example"}, "X-Person": {strconv.FormatInt(r.a.ID, 10)}}); err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("foreign origin: err=%v resp=%v", err, resp)
	}
	// Anonymous (valid Origin, no auth) -> 401
	if _, resp, err := r.dialRaw(http.Header{"Origin": {r.ts.URL}}); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("anonymous: err=%v resp=%v", err, resp)
	}
	// Disabled person -> 401
	if _, err := r.db.Exec(`UPDATE chat_person SET disabled_at=1 WHERE id=?`, r.b.ID); err != nil {
		t.Fatal(err)
	}
	if _, resp, err := r.dialRaw(http.Header{"Origin": {r.ts.URL}, "X-Person": {strconv.FormatInt(r.b.ID, 10)}}); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("disabled person: err=%v resp=%v", err, resp)
	}

	// Custom CheckOrigin (exact origin match like auth.CheckOrigin)
	r2 := newHubRig(t, func(env *Env) {
		env.CheckOrigin = func(req *http.Request) bool {
			return req.Header.Get("Origin") == "https://chat.example"
		}
	})
	if _, resp, err := r2.dialRaw(http.Header{"Origin": {r2.ts.URL}, "X-Person": {strconv.FormatInt(r2.a.ID, 10)}}); err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("custom origin mismatch: err=%v resp=%v", err, resp)
	}
	ws, resp, err := r2.dialRaw(http.Header{"Origin": {"https://chat.example"}, "X-Person": {strconv.FormatInt(r2.a.ID, 10)}})
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("custom origin match: err=%v resp=%v", err, resp)
	}
	_ = ws.CloseNow()
}

func TestReadyContainsMeAndConvs(t *testing.T) {
	r := newHubRig(t, nil)
	r.hub.SetReadyMeta(func(p Principal) map[string]any {
		return map[string]any{"extraFlag": true, "v": 999}
	})
	if w := r.restDo(r.admin.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-seed1","body":"hello"}`, r.dirA)); w.Code != 200 {
		t.Fatalf("seed msg: %d %s", w.Code, w.Body)
	}

	_, ready := r.dialAs(r.a.ID, "dev-a")
	if ready["v"] != float64(1) {
		t.Fatalf("v=%v (must not be overwritten by extra)", ready["v"])
	}
	if ready["extraFlag"] != true {
		t.Fatalf("extraFlag=%v", ready["extraFlag"])
	}
	if ready["serverTime"] != float64(r.now.Load()) {
		t.Fatalf("serverTime=%v", ready["serverTime"])
	}
	me, _ := ready["me"].(map[string]any)
	if me["personId"] != float64(r.a.ID) || me["role"] != "member" || me["name"] != "Ayu" || me["method"] != "test" {
		t.Fatalf("me=%v", me)
	}
	convs, _ := ready["convs"].([]any)
	if len(convs) != 3 { // family, dirA, kids
		t.Fatalf("expected 3 convs for A, got %d: %v", len(convs), convs)
	}
	var sawDirA bool
	for _, raw := range convs {
		c := raw.(map[string]any)
		if c["id"] == float64(r.dirB) {
			t.Fatal("A must not see B's direct chat in ready")
		}
		if c["id"] == float64(r.dirA) {
			sawDirA = true
			if c["unread"] != float64(1) || c["lastMsgId"] != float64(1) {
				t.Fatalf("dirA counts wrong: %v", c)
			}
		}
	}
	if !sawDirA {
		t.Fatal("dirA missing from ready.convs")
	}
}

func TestSendDeliversToMembersOnlyAndAcksSender(t *testing.T) {
	r := newHubRig(t, nil)
	wsAdmin, _ := r.dialAs(r.admin.ID, "adm")
	wsA, _ := r.dialAs(r.a.ID, "dev-a")
	wsB, _ := r.dialAs(r.b.ID, "dev-b")

	wsA.write(map[string]any{
		"t": "send", "conv": r.dirA, "clientId": "client-ws-01", "kind": "text", "body": "rahasiaku",
	})

	// wsA gets both ack and msg (order may be msg then ack because afterPost runs before sendAck).
	var gotAck, gotMsg map[string]any
	for i := 0; i < 2; i++ {
		f := wsA.read()
		switch f["t"] {
		case "ack":
			gotAck = f
		case "msg":
			gotMsg = f
		default:
			t.Fatalf("unexpected frame on sender: %v", f)
		}
	}
	if gotAck["clientId"] != "client-ws-01" || gotAck["id"].(float64) <= 0 || gotAck["err"] != nil {
		t.Fatalf("bad ack: %v", gotAck)
	}
	senderM := gotMsg["m"].(map[string]any)
	if gotMsg["conv"] != float64(r.dirA) || senderM["body"] != "rahasiaku" || senderM["clientId"] != "client-ws-01" {
		t.Fatalf("bad sender msg: %v", gotMsg)
	}

	// Admin receives msg without sender's clientId.
	admMsg := wsAdmin.read()
	if admMsg["t"] != "msg" || admMsg["conv"] != float64(r.dirA) {
		t.Fatalf("admin got %v", admMsg)
	}
	admM := admMsg["m"].(map[string]any)
	if admM["body"] != "rahasiaku" || admM["clientId"] != nil {
		t.Fatalf("admin msg leaked clientId or wrong body: %v", admM)
	}

	// Child B must NEVER see child A's direct conversation.
	wsB.expectNone(100 * time.Millisecond)

	// Child B attempting to send to dirA gets error ack and nothing is stored or broadcast.
	wsB.write(map[string]any{
		"t": "send", "conv": r.dirA, "clientId": "client-ws-02", "kind": "text", "body": "sneak",
	})
	errAck := wsB.read()
	if errAck["t"] != "ack" || errAck["clientId"] != "client-ws-02" {
		t.Fatalf("expected ack, got %v", errAck)
	}
	errObj, _ := errAck["err"].(map[string]any)
	if errObj["code"] != "not_found" {
		t.Fatalf("expected not_found error ack, got %v", errAck)
	}
	wsAdmin.expectNone(80 * time.Millisecond)

	// Idempotent retry from A returns ack with same id without re-broadcasting msg.
	wsA.write(map[string]any{
		"t": "send", "conv": r.dirA, "clientId": "client-ws-01", "kind": "text", "body": "rahasiaku",
	})
	retryAck := wsA.read()
	if retryAck["t"] != "ack" || retryAck["id"] != gotAck["id"] {
		t.Fatalf("retry ack=%v want id=%v", retryAck, gotAck["id"])
	}
	wsAdmin.expectNone(80 * time.Millisecond)
}

func TestReadFrameBroadcastsReceipt(t *testing.T) {
	r := newHubRig(t, nil)
	wsAdmin, _ := r.dialAs(r.admin.ID, "adm")
	wsA, _ := r.dialAs(r.a.ID, "dev-a")
	wsB, _ := r.dialAs(r.b.ID, "dev-b")

	w := r.restDo(r.admin.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"ping"}`, r.dirA))
	m := msgOf(t, w)
	if f := wsAdmin.read(); f["t"] != "msg" {
		t.Fatalf("expected msg, got %v", f)
	}
	if f := wsA.read(); f["t"] != "msg" {
		t.Fatalf("expected msg, got %v", f)
	}

	wsA.write(map[string]any{"t": "read", "conv": r.dirA, "upTo": m.ID})

	admRead := wsAdmin.read()
	if admRead["t"] != "read" || admRead["conv"] != float64(r.dirA) || admRead["by"] != float64(r.a.ID) || admRead["upTo"] != float64(m.ID) {
		t.Fatalf("admin read=%v", admRead)
	}
	aRead := wsA.read()
	if aRead["t"] != "read" || aRead["by"] != float64(r.a.ID) || aRead["upTo"] != float64(m.ID) {
		t.Fatalf("a read=%v", aRead)
	}
	wsB.expectNone(80 * time.Millisecond)

	// Observer (admin in r.kids) does not produce read receipts.
	mk := msgOf(t, r.restDo(r.a.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0002","body":"kids"}`, r.kids)))
	_ = wsAdmin.read()
	_ = wsA.read()
	_ = wsB.read()
	wsAdmin.write(map[string]any{"t": "read", "conv": r.kids, "upTo": mk.ID})
	wsA.expectNone(80 * time.Millisecond)
	wsB.expectNone(80 * time.Millisecond)
}

type deleteOriginalPolicy struct {
	DefaultPolicy
	adminID int64
}

func (d deleteOriginalPolicy) KeepOriginal(p Principal, _ Message) bool { return p.PersonID != d.adminID }
func (d deleteOriginalPolicy) ShowOriginal(p Principal, _ Message) bool { return p.PersonID == d.adminID }

func TestRestAndSocketSendShareOnePath(t *testing.T) {
	r := newHubRig(t, func(env *Env) {
		env.Limits.MessagesPerMinute = 3
	})
	r.core.env.Policy = deleteOriginalPolicy{DefaultPolicy: DefaultPolicy{DeleteWindowSeconds: 900}, adminID: r.admin.ID}

	wsAdmin, _ := r.dialAs(r.admin.ID, "adm")
	wsA, _ := r.dialAs(r.a.ID, "dev-a")
	wsB, _ := r.dialAs(r.b.ID, "dev-b")

	// REST send reaches connected sockets.
	m1 := msgOf(t, r.restDo(r.a.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-rest1","body":"via rest"}`, r.family)))
	for _, ws := range []*testConn{wsAdmin, wsA, wsB} {
		f := ws.read()
		if f["t"] != "msg" || f["m"].(map[string]any)["id"] != float64(m1.ID) {
			t.Fatalf("expected rest msg on socket, got %v", f)
		}
	}

	// WS send is visible via REST GET and consumes from the same rate limiter (MessagesPerMinute=3).
	wsA.write(map[string]any{"t": "send", "conv": r.family, "clientId": "client-ws-r2", "body": "via ws 2"})
	for _, ws := range []*testConn{wsAdmin, wsB} {
		_ = ws.read()
	}
	_, _ = wsA.read(), wsA.read()

	wsA.write(map[string]any{"t": "send", "conv": r.family, "clientId": "client-ws-r3", "body": "via ws 3"})
	for _, ws := range []*testConn{wsAdmin, wsB} {
		_ = ws.read()
	}
	_, _ = wsA.read(), wsA.read()

	// 4th send via WS hits the shared rate limit.
	wsA.write(map[string]any{"t": "send", "conv": r.family, "clientId": "client-ws-r4", "body": "too fast"})
	ack4 := wsA.read()
	if ack4["t"] != "ack" || ack4["err"].(map[string]any)["code"] != "rate_limited" {
		t.Fatalf("expected rate_limited ack, got %v", ack4)
	}
	// 4th send via REST also hits the exact same rate limit.
	if w := r.restDo(r.a.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-rest4","body":"too fast"}`, r.family)); w.Code != 429 {
		t.Fatalf("expected 429 on REST after WS tokens spent, got %d", w.Code)
	}

	// GET /api/chat/msgs returns all 3 stored messages.
	w := r.restDo(r.b.ID, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.family), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "via ws 3") {
		t.Fatalf("GET msgs: %d %s", w.Code, w.Body)
	}

	// Deleting over REST broadcasts tombstone msg frame (original only to admin).
	if w := r.restDo(r.a.ID, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, m1.ID)); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	admTomb := wsAdmin.read()["m"].(map[string]any)
	if admTomb["deleted"] != true || admTomb["original"] != "via rest" {
		t.Fatalf("admin tombstone=%v", admTomb)
	}
	aTomb := wsA.read()["m"].(map[string]any)
	if aTomb["deleted"] != true || aTomb["original"] != nil {
		t.Fatalf("a tombstone=%v", aTomb)
	}
	bTomb := wsB.read()["m"].(map[string]any)
	if bTomb["deleted"] != true || bTomb["original"] != nil {
		t.Fatalf("sibling tombstone=%v", bTomb)
	}

	// Direct Hub.Broadcast and Hub.ToPerson (used by family cards and snapshots).
	r.hub.Broadcast(r.dirA, CardFrame{T: "card", Conv: r.dirA, MsgID: m1.ID, Card: CardView{Kind: "extra_time", State: "approved"}})
	if f := wsA.read(); f["t"] != "card" || f["msgId"] != float64(m1.ID) {
		t.Fatalf("card on A: %v", f)
	}
	if f := wsAdmin.read(); f["t"] != "card" {
		t.Fatalf("card on Admin: %v", f)
	}
	wsB.expectNone(50 * time.Millisecond)

	r.hub.ToPerson(r.b.ID, map[string]any{"t": "snapshot", "asOf": 123})
	if f := wsB.read(); f["t"] != "snapshot" || f["asOf"] != float64(123) {
		t.Fatalf("snapshot on B: %v", f)
	}
	wsA.expectNone(50 * time.Millisecond)
}

func TestFocusFrameDrivesPresence(t *testing.T) {
	r := newHubRig(t, nil)

	// Wire real push.Service + Notifier to verify SetPresence skips push when visible.
	gotPush := make(chan []byte, 10)
	fakePush := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		gotPush <- b
		w.WriteHeader(201)
	}))
	t.Cleanup(fakePush.Close)

	svc, err := push.New(push.Options{DB: r.db, AllowEndpoint: func(*url.URL) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	pctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	svc.Start(pctx)
	n := r.core.EnablePush(svc)
	n.after = func(_ time.Duration, f func()) func() bool {
		go f()
		return func() bool { return true }
	}
	u := newUA(t)
	if err := svc.Subscribe(context.Background(), r.a.ID, "cred-a", fakePush.URL+"/a",
		base64.RawURLEncoding.EncodeToString(u.priv.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(u.auth), false, ""); err != nil {
		t.Fatal(err)
	}

	ws1, _ := r.dialAs(r.a.ID, "cred-a")
	ws2, _ := r.dialAs(r.a.ID, "cred-a-2")
	if r.hub.HasVisibleSocket(r.a.ID) {
		t.Fatal("initial presence before focus must be false")
	}

	ws1.write(map[string]any{"t": "focus", "visible": true})
	deadline := time.Now().Add(2 * time.Second)
	for !r.hub.HasVisibleSocket(r.a.ID) {
		if time.Now().After(deadline) {
			t.Fatal("presence did not become true after focus:true")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Message while visible -> NO push.
	if w := r.restDo(r.admin.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-vis1","body":"seen"}`, r.dirA)); w.Code != 200 {
		t.Fatal(w.Code)
	}
	_ = ws1.read()
	_ = ws2.read()
	time.Sleep(100 * time.Millisecond)
	select {
	case <-gotPush:
		t.Fatal("push must be skipped when person has visible socket")
	default:
	}

	// Second socket says visible:false, but first is still visible:true -> still true.
	ws2.write(map[string]any{"t": "focus", "visible": false})
	time.Sleep(30 * time.Millisecond)
	if !r.hub.HasVisibleSocket(r.a.ID) {
		t.Fatal("presence must remain true while ws1 is visible")
	}

	// First socket says visible:false -> becomes false, and push IS sent.
	ws1.write(map[string]any{"t": "focus", "visible": false})
	deadline = time.Now().Add(2 * time.Second)
	for r.hub.HasVisibleSocket(r.a.ID) {
		if time.Now().After(deadline) {
			t.Fatal("presence did not become false")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w := r.restDo(r.admin.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-hid1","body":"hidden"}`, r.dirA)); w.Code != 200 {
		t.Fatal(w.Code)
	}
	select {
	case <-gotPush:
	case <-time.After(3 * time.Second):
		t.Fatal("expected push when socket is not visible")
	}

	// Closing a visible socket drops presence back to false.
	ws1.write(map[string]any{"t": "focus", "visible": true})
	for !r.hub.HasVisibleSocket(r.a.ID) {
		time.Sleep(10 * time.Millisecond)
	}
	_ = ws1.ws.CloseNow()
	ws1.expectClosed()
	deadline = time.Now().Add(2 * time.Second)
	for r.hub.HasVisibleSocket(r.a.ID) {
		if time.Now().After(deadline) {
			t.Fatal("presence stayed true after visible socket closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSlowClientIsDroppedNotBlocking(t *testing.T) {
	r := newHubRig(t, nil)
	// Connect slow client directly WITHOUT a reader goroutine so TCP buffers fill.
	wsSlow, resp, err := r.dialRaw(http.Header{"Origin": {r.ts.URL}, "X-Person": {strconv.FormatInt(r.a.ID, 10)}})
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("slow dial: %v %v", err, resp)
	}
	t.Cleanup(func() { _ = wsSlow.CloseNow() })
	wsFast, _ := r.dialAs(r.b.ID, "fast")

	const total = 200
	fastDone := make(chan int, 1)
	go func() {
		count := 0
		for count < total {
			_ = wsFast.read()
			count++
		}
		fastDone <- count
	}()

	// 32 KiB payload × 200 = ~6.4 MiB exceeds loopback TCP buffers so wsSlow's
	// writeLoop blocks, its 64-frame queue overflows, and it is dropped without
	// slowing Broadcast or wsFast.
	big := strings.Repeat("x", 32<<10)
	start := time.Now()
	for i := 0; i < total; i++ {
		r.hub.Broadcast(r.family, map[string]any{"t": "card", "n": i, "pad": big})
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Broadcast blocked for %v", elapsed)
	}

	if got := <-fastDone; got != total {
		t.Fatalf("fast client received %d/%d frames", got, total)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		r.hub.mu.RLock()
		n := len(r.hub.conns)
		r.hub.mu.RUnlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slow client was not dropped (conns=%d)", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOversizedFrameClosesSocket(t *testing.T) {
	r := newHubRig(t, nil)
	ws, _ := r.dialAs(r.a.ID, "dev-a")

	oversized := fmt.Sprintf(`{"t":"send","conv":%d,"clientId":"client-big1","body":%q}`, r.family, strings.Repeat("a", (64<<10)+100))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = ws.ws.Write(ctx, websocket.MessageText, []byte(oversized))
	ws.expectClosed()
}

func TestIdleSocketClosedAfter60Seconds(t *testing.T) {
	r := newHubRig(t, func(env *Env) {
		env.Limits.WSPing = 10 * time.Millisecond
		env.Limits.WSDead = 60 * time.Second
	})
	ws, _ := r.dialAs(r.a.ID, "dev-a")

	// Advance 30s and send a frame: refreshes the 60s deadline.
	r.now.Add(30)
	ws.write(map[string]any{"t": "pong"})
	time.Sleep(25 * time.Millisecond)

	// Advance 45s from the last frame (75s total, < 60s idle): still alive!
	r.now.Add(45)
	time.Sleep(30 * time.Millisecond)
	ws.write(map[string]any{"t": "ping"})
	gotPong := false
	for i := 0; i < 4; i++ {
		if ws.read()["t"] == "pong" {
			gotPong = true
			break
		}
	}
	if !gotPong {
		t.Fatal("expected pong while under 60s idle")
	}

	// Advance 61s with no frames from client: server must close socket.
	r.now.Add(61)
	ws.expectClosed()
}

func TestSocketCapAndUpgradeRateLimit(t *testing.T) {
	// Part 1: Socket cap (shrunk to 3 so rate limit of 10/min does not interfere).
	rCap := newHubRig(t, func(env *Env) {
		env.Limits.MaxSockets = 3
	})
	var conns []*testConn
	for i := 0; i < 3; i++ {
		ws, _ := rCap.dialAs(rCap.a.ID, fmt.Sprintf("c-%d", i))
		conns = append(conns, ws)
	}
	if _, resp, err := rCap.dialRaw(http.Header{"Origin": {rCap.ts.URL}, "X-Person": {strconv.FormatInt(rCap.a.ID, 10)}}); err == nil || resp == nil || resp.StatusCode != 503 {
		t.Fatalf("over cap: err=%v resp=%v", err, resp)
	}
	_ = conns[0].ws.CloseNow()
	conns[0].expectClosed()
	deadline := time.Now().Add(2 * time.Second)
	for {
		ws, resp, err := rCap.dialRaw(http.Header{"Origin": {rCap.ts.URL}, "X-Person": {strconv.FormatInt(rCap.a.ID, 10)}})
		if err == nil {
			_ = ws.CloseNow()
			break
		}
		if resp == nil || resp.StatusCode != 503 || time.Now().After(deadline) {
			t.Fatalf("after closing one socket: err=%v resp=%v", err, resp)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Part 2: 10 upgrades a minute per IP.
	rLim := newHubRig(t, nil)
	for i := 0; i < 10; i++ {
		ws, resp, err := rLim.dialRaw(http.Header{
			"Origin":    {rLim.ts.URL},
			"X-Person":  {strconv.FormatInt(rLim.a.ID, 10)},
			"X-Test-IP": {"198.51.100.10"},
		})
		if err != nil || resp.StatusCode != 101 {
			t.Fatalf("upgrade %d failed: err=%v resp=%v", i+1, err, resp)
		}
		_ = ws.CloseNow()
	}
	if _, resp, err := rLim.dialRaw(http.Header{
		"Origin":    {rLim.ts.URL},
		"X-Person":  {strconv.FormatInt(rLim.a.ID, 10)},
		"X-Test-IP": {"198.51.100.10"},
	}); err == nil || resp == nil || resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("11th upgrade from same IP: err=%v resp=%v", err, resp)
	}
	wsOther, resp, err := rLim.dialRaw(http.Header{
		"Origin":    {rLim.ts.URL},
		"X-Person":  {strconv.FormatInt(rLim.a.ID, 10)},
		"X-Test-IP": {"198.51.100.11"},
	})
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("other IP failed: err=%v resp=%v", err, resp)
	}
	_ = wsOther.CloseNow()
}

func TestRevokedDeviceSocketIsClosed(t *testing.T) {
	r := newHubRig(t, nil)
	wsRev1, _ := r.dialAs(r.a.ID, "dev-revoked")
	wsRev2, _ := r.dialAs(r.a.ID, "dev-revoked")
	wsKeep, _ := r.dialAs(r.b.ID, "dev-active")

	r.core.CredentialGone("dev-revoked")

	wsRev1.expectClosed()
	wsRev2.expectClosed()

	wsKeep.write(map[string]any{"t": "ping"})
	if f := wsKeep.read(); f["t"] != "pong" {
		t.Fatalf("unrelated socket broke: %v", f)
	}
}

func TestUnknownFrameTypeIgnored(t *testing.T) {
	r := newHubRig(t, nil)
	ws, _ := r.dialAs(r.a.ID, "dev-a")

	ws.write(map[string]any{"t": "call.invite", "conv": r.dirA})
	ws.write(map[string]any{"t": "future.unknown", "data": 42})

	ws.write(map[string]any{"t": "ping"})
	if f := ws.read(); f["t"] != "pong" {
		t.Fatalf("expected pong after unknown frames, got %v", f)
	}
}

func TestNoGoroutineLeakAfterClose(t *testing.T) {
	r := newHubRig(t, nil)
	ws0, _ := r.dialAs(r.a.ID, "warm")
	_ = ws0.ws.CloseNow()
	ws0.expectClosed()
	time.Sleep(50 * time.Millisecond)

	base := runtime.NumGoroutine()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ws, _ := r.dialAs(r.a.ID, fmt.Sprintf("g-%d", idx))
			ws.write(map[string]any{"t": "focus", "visible": true})
			ws.write(map[string]any{"t": "ping"})
			_ = ws.read()
			if idx%2 == 0 {
				_ = ws.ws.CloseNow()
			}
		}(i)
	}
	wg.Wait()
	r.hub.Close()

	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines leaked: before=%d after=%d", base, runtime.NumGoroutine())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A member's lastRead rides in ready and in /api/chat/me, so the "Dibaca" ticks
// are right after a reload and not only after a live read frame.
func TestReadyAndMeCarryLastReadPerMember(t *testing.T) {
	r := newHubRig(t, nil)
	w := r.restDo(r.admin.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-seed1","body":"hello"}`, r.dirA))
	if w.Code != 200 {
		t.Fatalf("seed msg: %d %s", w.Code, w.Body)
	}
	if w := r.restDo(r.a.ID, "POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":1}`, r.dirA)); w.Code != 200 {
		t.Fatalf("read: %d %s", w.Code, w.Body)
	}
	lastRead := func(convs []any, person int64) float64 {
		for _, raw := range convs {
			c := raw.(map[string]any)
			if c["id"] != float64(r.dirA) {
				continue
			}
			for _, m := range c["members"].([]any) {
				mm := m.(map[string]any)
				if mm["personId"] == float64(person) {
					v, ok := mm["lastRead"].(float64)
					if !ok {
						t.Fatalf("member %d has no lastRead: %v", person, mm)
					}
					return v
				}
			}
		}
		t.Fatalf("member %d not found", person)
		return -1
	}

	_, ready := r.dialAs(r.admin.ID, "dev-admin")
	convs, _ := ready["convs"].([]any)
	if got := lastRead(convs, r.a.ID); got != 1 {
		t.Fatalf("ready lastRead of A = %v, want 1", got)
	}
	if got := lastRead(convs, r.admin.ID); got != 0 {
		t.Fatalf("ready lastRead of admin = %v, want 0", got)
	}

	me := r.restDo(r.admin.ID, "GET", "/api/chat/me", "")
	var body struct {
		Convs []any `json:"convs"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if got := lastRead(body.Convs, r.a.ID); got != 1 {
		t.Fatalf("me lastRead of A = %v, want 1", got)
	}
}
