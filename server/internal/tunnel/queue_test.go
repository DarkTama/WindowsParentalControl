package tunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

// qenv is an env with the queue hooks installed and a header-driven Identify.
type qenv struct {
	*env
	q   *OfflineQueue
	clk *clock
}

func newQEnv(t *testing.T) *qenv {
	t.Helper()
	clk := &clock{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	e := newEnv(t, func(d *app.Deps) {
		d.Now = clk.now
		d.Cfg.Location = time.UTC
	})
	q := e.s.queue
	OfflineHook, OnHello, OnAck = q.offlineHook, q.onHello, q.onAck
	CheckOrigin = func(*http.Request) bool { return true }
	Identify = func(r *http.Request) app.Identity {
		switch r.Header.Get("X-Test-Role") {
		case "admin":
			return app.Identity{Role: RoleAdmin}
		case "child":
			return app.Identity{Role: RoleChild, ChildSid: r.Header.Get("X-Test-Sid"), DeviceID: r.Header.Get("X-Test-Device")}
		}
		return app.Identity{Role: RoleAnon}
	}
	e.pairPC()
	return &qenv{env: e, q: q, clk: clk}
}

func (e *qenv) seedChild(sid string) {
	e.t.Helper()
	var pc string
	if err := e.s.d.DB.QueryRow(`SELECT pc_id FROM pcs LIMIT 1`).Scan(&pc); err != nil {
		e.t.Fatal(err)
	}
	e.s.d.DB.Exec(`INSERT OR REPLACE INTO children(pc_id, sid, name) VALUES(?,?,?)`, pc, sid, "Kid "+sid)
}

func (e *qenv) enqueue(sid, kind string) (int64, error) {
	return e.q.Enqueue(context.Background(), sid, kind, json.RawMessage(`{"minutes":15}`))
}

// frames pumps one connection into a channel: reading with a short context
// would close the socket, so every read uses the background context.
var pumps sync.Map

func pump(ws *websocket.Conn) chan []byte {
	if c, ok := pumps.Load(ws); ok {
		return c.(chan []byte)
	}
	c := make(chan []byte, 64)
	pumps.Store(ws, c)
	go func() {
		for {
			_, b, err := ws.Read(context.Background())
			if err != nil {
				close(c)
				return
			}
			c <- b
		}
	}()
	return c
}

func readFrame(t *testing.T, ws *websocket.Conn, wait time.Duration) (Queue, bool) {
	t.Helper()
	select {
	case b, ok := <-pump(ws):
		if !ok {
			return Queue{}, false
		}
		var head struct{ Type string }
		json.Unmarshal(b, &head)
		if head.Type != TypeQueue {
			t.Fatalf("PC received a %q frame, only queue frames are allowed: %s", head.Type, b)
		}
		var q Queue
		json.Unmarshal(b, &q)
		return q, true
	case <-time.After(wait):
		return Queue{}, false
	}
}

func ack(t *testing.T, ws *websocket.Conn, seq int64, result, code string) {
	t.Helper()
	writeJSON(t, ws, Ack{Type: TypeAck, Seq: seq, Result: result, Code: code})
}

func (e *qenv) status(seq int64) (string, string) {
	var st, code string
	e.s.d.DB.QueryRow(`SELECT status, COALESCE(code,'') FROM queue WHERE seq = ?`, seq).Scan(&st, &code)
	return st, code
}

func TestQueueOnePerChildPerKind(t *testing.T) {
	e := newQEnv(t)
	e.seedChild("S-1")
	if _, err := e.enqueue("S-1", KindExtension); err != nil {
		t.Fatal(err)
	}
	if _, err := e.enqueue("S-1", KindExtension); err != ErrQueuePending {
		t.Fatalf("second extension: %v", err)
	}
	if _, err := e.enqueue("S-1", KindScheduleChange); err != nil {
		t.Fatalf("schedule ask must be allowed: %v", err)
	}
}

func TestQueueCaps(t *testing.T) {
	e := newQEnv(t)
	e.seedChild("S-1")
	for _, k := range []string{"k1", "k2", "k3", "k4", "k5"} {
		if _, err := e.enqueue("S-1", k); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.enqueue("S-1", "k6"); err != ErrQueueFull {
		t.Fatalf("6th for one child: %v", err)
	}
	for _, sid := range []string{"A", "B", "C"} { // 5 + 3*5 = 20
		e.seedChild(sid)
		for _, k := range []string{"k1", "k2", "k3", "k4", "k5"} {
			if _, err := e.enqueue(sid, k); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.seedChild("D")
	if _, err := e.enqueue("D", "k1"); err != ErrQueueFull {
		t.Fatalf("21st overall: %v", err)
	}
}

func TestDeliveredInOrderOneAtATime(t *testing.T) {
	e := newQEnv(t)
	e.seedChild("S-1")
	var seqs []int64
	for _, k := range []string{"k1", "k2", "k3"} {
		s, _ := e.enqueue("S-1", k)
		seqs = append(seqs, s)
	}
	ws := e.connect()
	for i, want := range seqs {
		f, ok := readFrame(t, ws, 3*time.Second)
		if !ok || f.Seq != want {
			t.Fatalf("frame %d: got %+v ok=%v want seq %d", i, f, ok, want)
		}
		if _, more := readFrame(t, ws, 300*time.Millisecond); more {
			t.Fatalf("next frame arrived before the ack of seq %d", want)
		}
		ack(t, ws, want, AckApplied, "")
	}
	time.Sleep(100 * time.Millisecond)
	for _, s := range seqs {
		if st, _ := e.status(s); st != "applied" {
			t.Fatalf("seq %d: %s", s, st)
		}
	}
}

func TestNothingIsGrantedOnlyQueued(t *testing.T) {
	e := newQEnv(t)
	e.seedChild("S-1")
	e.enqueue("S-1", KindExtension)
	e.enqueue("S-1", KindScheduleChange)
	ws := e.connect()
	for i := 0; i < 2; i++ {
		f, ok := readFrame(t, ws, 3*time.Second) // fails the test on any non-queue frame
		if !ok {
			t.Fatal("missing frame")
		}
		if f.Kind != KindExtension && f.Kind != KindScheduleChange {
			t.Fatalf("kind %q", f.Kind)
		}
		ack(t, ws, f.Seq, AckApplied, "")
	}
	if _, more := readFrame(t, ws, 300*time.Millisecond); more {
		t.Fatal("extra frame")
	}
}

func TestExpiredAndStaleDayAndRevokedDropped(t *testing.T) {
	e := newQEnv(t)
	for _, s := range []string{"S-1", "S-2", "S-3", "S-4"} {
		e.seedChild(s)
	}
	var pc string
	e.s.d.DB.QueryRow(`SELECT pc_id FROM pcs LIMIT 1`).Scan(&pc)
	e.s.d.DB.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at) VALUES('dead', ?, 'S-3', 'h1', 'x', 'revoked', 1)`, pc)

	t1 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	e.clk.set(t1)
	expired, _ := e.enqueue("S-1", KindScheduleChange)
	t2 := time.Date(2026, 12, 10, 23, 0, 0, 0, time.UTC)
	e.clk.set(t2)
	stale, _ := e.enqueue("S-2", KindExtension)
	revoked, err := e.q.Enqueue(WithDevice(context.Background(), "dead"), "S-3", KindScheduleChange, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	fine, _ := e.enqueue("S-4", KindScheduleChange)

	e.clk.set(t1.Add(24*time.Hour + time.Second)) // 12-11 12:00:01
	ws := e.connect()
	f, ok := readFrame(t, ws, 3*time.Second)
	if !ok || f.Seq != fine {
		t.Fatalf("only seq %d should be delivered, got %+v", fine, f)
	}
	ack(t, ws, fine, AckApplied, "")
	time.Sleep(100 * time.Millisecond)
	for seq, want := range map[int64]string{expired: CodeQueueExpired, stale: CodeQueueStaleDay, revoked: CodeQueueRevoked} {
		if st, code := e.status(seq); st != "dropped" || code != want {
			t.Fatalf("seq %d: %s %q want dropped %q", seq, st, code, want)
		}
	}
	if st, _ := e.status(fine); st != "applied" {
		t.Fatalf("fine: %s", st)
	}
}

func TestPrecheckDropsEveryEndedDeviceStatus(t *testing.T) {
	e := newQEnv(t)
	e.seedChild("S-1")
	var pc string
	e.s.d.DB.QueryRow(`SELECT pc_id FROM pcs LIMIT 1`).Scan(&pc)
	e.clk.set(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	for i, st := range []string{"revoked", "declined", "expired", "superseded", "active"} {
		id := "dev-" + st
		e.s.d.DB.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at) VALUES(?, ?, 'S-1', ?, 'x', ?, 1)`, id, pc, "h"+st, st)
		want := CodeQueueRevoked
		if st == "active" {
			want = ""
		}
		got := e.q.precheck(row{deviceID: id, expiry: e.clk.now().Add(time.Hour).Unix(), createdAt: e.clk.now().Unix()})
		if got != want {
			t.Errorf("%d %s: precheck %q, want %q", i, st, got, want)
		}
	}
}

func TestReconnectMidApplyDoesNotDuplicate(t *testing.T) {
	e := newQEnv(t)
	e.seedChild("S-1")
	seq, _ := e.enqueue("S-1", KindExtension)
	applied := map[int64]int{} // the fake PC's applied_queue: seq -> creates
	apply := func(f Queue) {
		if applied[f.Seq] == 0 {
			applied[f.Seq] = 1 // the PC creates the request once per seq
		}
	}
	ws := e.connect()
	f, ok := readFrame(t, ws, 3*time.Second)
	if !ok || f.Seq != seq {
		t.Fatalf("first delivery: %+v", f)
	}
	apply(f)
	ws.CloseNow() // dies after the PC applied, before the ack
	time.Sleep(200 * time.Millisecond)
	if st, _ := e.status(seq); st != "queued" {
		t.Fatalf("must stay queued without an ack: %s", st)
	}
	ws2 := e.connect()
	f2, ok := readFrame(t, ws2, 3*time.Second)
	if !ok || f2.Seq != seq {
		t.Fatalf("resend: %+v ok=%v", f2, ok)
	}
	apply(f2)
	ack(t, ws2, seq, AckApplied, "")
	time.Sleep(100 * time.Millisecond)
	if applied[seq] != 1 {
		t.Fatalf("created %d times", applied[seq])
	}
	if st, _ := e.status(seq); st != "applied" {
		t.Fatalf("status %s", st)
	}
}

func (e *qenv) do(method, path, role, body string, hdr ...string) (*http.Response, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
	req.Header.Set("Origin", e.ts.URL)
	req.Header.Set("Content-Type", "application/json")
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestOfflineStateAndTurnRefusal(t *testing.T) {
	e := newQEnv(t)
	e.seedChild("S-1")
	kid := []string{"X-Test-Sid", "S-1", "X-Test-Device", "d1"}
	resp, b := e.do("POST", "/api/request", "child", `{"requestType":"extension","minutes":15,"reason":"pr","username":"Other"}`, kid...)
	if resp.StatusCode != 202 || !strings.Contains(string(b), `"queued":true`) {
		t.Fatalf("ask: %d %s", resp.StatusCode, b)
	}
	var payload string
	e.s.d.DB.QueryRow(`SELECT payload FROM queue`).Scan(&payload)
	if strings.Contains(payload, "username") {
		t.Fatalf("username must not be stored: %s", payload)
	}
	resp, b = e.do("POST", "/api/request", "child", `{"requestType":"extension","minutes":30}`, kid...)
	if resp.StatusCode != 409 || !strings.Contains(string(b), "queue.pending") {
		t.Fatalf("second ask: %d %s", resp.StatusCode, b)
	}
	resp, b = e.do("GET", "/api/request/state?user=Other", "child", "", kid...)
	var st struct {
		PcOffline bool
		Queued    []struct {
			Kind    string
			Minutes int
			Status  string
		}
	}
	json.Unmarshal(b, &st)
	if resp.StatusCode != 200 || !st.PcOffline || len(st.Queued) != 1 || st.Queued[0].Kind != "extension" || st.Queued[0].Minutes != 15 || st.Queued[0].Status != "queued" {
		t.Fatalf("state: %d %s", resp.StatusCode, b)
	}
	resp, b = e.do("POST", "/api/turn", "child", `{}`, kid...)
	if resp.StatusCode != 503 || !strings.Contains(string(b), "turn.pc_off") {
		t.Fatalf("turn: %d %s", resp.StatusCode, b)
	}
	resp, _ = e.do("GET", "/request", "child", "", kid...)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/chat#/fam" {
		t.Fatalf("child page: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// another child's state is not visible
	e.seedChild("S-2")
	_, b = e.do("GET", "/api/request/state", "child", "", "X-Test-Sid", "S-2")
	if strings.Contains(string(b), "extension") {
		t.Fatalf("leak: %s", b)
	}
}

func TestAdminPageWhenPCOffIsOfflineShell(t *testing.T) {
	e := newQEnv(t)
	resp, _ := e.do("GET", "/admin", "admin", "")
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/v/offline.html?next=%2Fadmin" {
		t.Fatalf("/admin: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, b := e.do("GET", "/v/offline.html", "admin", "")
	if resp.StatusCode != 200 || !bytes.Contains(b, []byte("offline.js")) {
		t.Fatalf("offline page: %d", resp.StatusCode)
	}
	if resp, _ = e.do("GET", "/v/offline.html", "", ""); resp.StatusCode != 302 {
		t.Fatalf("anon must not see the page: %d", resp.StatusCode)
	}
	if resp, _ = e.do("GET", "/api/vps/offline", "child", "", "X-Test-Sid", "S-1"); resp.StatusCode != 401 {
		t.Fatalf("child on offline api: %d", resp.StatusCode)
	}
	e.seedChild("S-1")
	e.enqueue("S-1", KindExtension)
	resp, b = e.do("GET", "/api/vps/offline", "admin", "")
	var o struct {
		QueuedByChild []struct{ Queued int }
		Devices       []any
		Passkeys      []any
	}
	if resp.StatusCode != 200 || json.Unmarshal(b, &o) != nil || len(o.QueuedByChild) != 1 || o.QueuedByChild[0].Queued != 1 {
		t.Fatalf("offline api: %d %s", resp.StatusCode, b)
	}
}
