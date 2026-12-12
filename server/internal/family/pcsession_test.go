package family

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

	"github.com/coder/websocket"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/devices"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

func TestPCSessionTokenSingleUse60Seconds(t *testing.T) {
	lr := newLinkRig(t, true)
	lr.admin()
	lr.children(sidA)
	lr.hello()

	var reply SessionCreateReply
	// Trigger via the registered tunnel op handler.
	args, _ := json.Marshal(SessionCreateArgs{ChildSid: sidA, ChildName: "Ayu", To: "ask"})
	ps := &pcSessionService{d: lr.d}
	rawOut, err := ps.rpcSessionCreate(context.Background(), "pc1", args)
	if err != nil {
		t.Fatalf("fam.session.create: %v", err)
	}
	reply = rawOut.(SessionCreateReply)
	if !strings.HasPrefix(reply.URL, testOrigin+"/pc#") || strings.Contains(reply.URL, "?") {
		t.Fatalf("bad fragment URL: %q", reply.URL)
	}
	_, tok, _ := strings.Cut(reply.URL, "#")

	// Token plaintext must never appear in the SQLite file.
	lr.db.Exec(`PRAGMA wal_checkpoint(FULL)`)
	for _, f := range []string{lr.db.Path, lr.db.Path + "-wal"} {
		b, err := os.ReadFile(f)
		if err == nil && bytes.Contains(b, []byte(tok)) {
			t.Fatalf("raw pc session token found in %s", f)
		}
	}

	// 20 goroutines redeem -> 1 success, 19 failures.
	var wg sync.WaitGroup
	var okCount, failCount atomic.Int32
	var cookieVal string
	var mu sync.Mutex
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest("POST", "/api/vps/pcsession/redeem", strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok)))
			req.Header.Set("Origin", testOrigin)
			req.RemoteAddr = fmt.Sprintf("10.2.0.%d:1234", i)
			w := httptest.NewRecorder()
			lr.mux.ServeHTTP(w, req)
			if w.Code == 200 {
				okCount.Add(1)
				if !strings.Contains(w.Body.String(), `"/chat#/ask"`) {
					t.Errorf("expected ask redirect, got %s", w.Body)
				}
				mu.Lock()
				cookieVal = deviceCookieValue(w)
				mu.Unlock()
			} else {
				failCount.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if okCount.Load() != 1 || failCount.Load() != 19 || cookieVal == "" {
		t.Fatalf("ok=%d fail=%d cookie=%q", okCount.Load(), failCount.Load(), cookieVal)
	}

	// 61 seconds -> expired token fails.
	raw2, err := ps.rpcSessionCreate(context.Background(), "pc1", args)
	if err != nil {
		t.Fatal(err)
	}
	_, tok2, _ := strings.Cut(raw2.(SessionCreateReply).URL, "#")
	lr.now.Add(61)
	req := httptest.NewRequest("POST", "/api/vps/pcsession/redeem", strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok2)))
	req.Header.Set("Origin", testOrigin)
	req.RemoteAddr = "10.3.0.1:1234"
	w := httptest.NewRecorder()
	lr.mux.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("expired pc session token: %d %s", w.Code, w.Body)
	}

	// One open token per child: creating a new token invalidates the previous unredeemed one.
	raw3, _ := ps.rpcSessionCreate(context.Background(), "pc1", args)
	_, tok3, _ := strings.Cut(raw3.(SessionCreateReply).URL, "#")
	raw4, _ := ps.rpcSessionCreate(context.Background(), "pc1", args)
	_, tok4, _ := strings.Cut(raw4.(SessionCreateReply).URL, "#")

	reqOld := httptest.NewRequest("POST", "/api/vps/pcsession/redeem", strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok3)))
	reqOld.Header.Set("Origin", testOrigin)
	reqOld.RemoteAddr = "10.3.0.2:1234"
	wOld := httptest.NewRecorder()
	lr.mux.ServeHTTP(wOld, reqOld)
	if wOld.Code != 400 {
		t.Fatalf("superseded token should fail: %d", wOld.Code)
	}

	reqNew := httptest.NewRequest("POST", "/api/vps/pcsession/redeem", strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok4)))
	reqNew.Header.Set("Origin", testOrigin)
	reqNew.RemoteAddr = "10.3.0.3:1234"
	wNew := httptest.NewRecorder()
	lr.mux.ServeHTTP(wNew, reqNew)
	if wNew.Code != 200 || !strings.Contains(wNew.Body.String(), `"/chat#/ask"`) {
		t.Fatalf("fresh token: %d %s", wNew.Code, wNew.Body)
	}
}

func TestPCSessionDeviceDoesNotCountAsPhone(t *testing.T) {
	lr := newLinkRig(t, true)
	lr.admin()
	lr.children(sidA)
	lr.hello()

	ps := &pcSessionService{d: lr.d}
	args, _ := json.Marshal(SessionCreateArgs{ChildSid: sidA, ChildName: "Ayu", To: "chat"})
	for i := 0; i < 5; i++ {
		rawOut, err := ps.rpcSessionCreate(context.Background(), "pc1", args)
		if err != nil {
			t.Fatal(err)
		}
		_, tok, _ := strings.Cut(rawOut.(SessionCreateReply).URL, "#")
		req := httptest.NewRequest("POST", "/api/vps/pcsession/redeem", strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok)))
		req.Header.Set("Origin", testOrigin)
		req.RemoteAddr = fmt.Sprintf("10.4.0.%d:1234", i)
		w := httptest.NewRecorder()
		lr.mux.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("redeem pc %d: %d %s", i, w.Code, w.Body)
		}
	}

	// First phone links as active despite 5 PC devices.
	tokPhone, _ := lr.createToken(sidA, "Ayu")
	wPhone := lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":"HP Ayu"}`, tokPhone), "HP Ayu", "10.4.1.1")
	if wPhone.Code != 200 || !strings.Contains(wPhone.Body.String(), `"status":"active"`) {
		t.Fatalf("first phone with 5 pc devices: %d %s", wPhone.Code, wPhone.Body)
	}

	list, err := devices.Default.List(context.Background(), "pc1")
	if err != nil || len(list) != 6 {
		t.Fatalf("list len=%d err=%v", len(list), err)
	}
	pcCount, phoneCount := 0, 0
	for _, d := range list {
		switch d.Kind {
		case KindPC:
			pcCount++
		case KindPhone:
			phoneCount++
		}
	}
	if pcCount != 5 || phoneCount != 1 {
		t.Fatalf("pcCount=%d phoneCount=%d", pcCount, phoneCount)
	}
}

func TestPCSessionExpiresAfterTwelveHours(t *testing.T) {
	lr := newLinkRig(t, true)
	lr.admin()
	lr.children(sidA)
	lr.hello()

	var gone []string
	lr.core.Env().OnCredentialGone = append(lr.core.Env().OnCredentialGone, func(id string) { gone = append(gone, id) })

	ps := &pcSessionService{d: lr.d}
	args, _ := json.Marshal(SessionCreateArgs{ChildSid: sidA, ChildName: "Ayu", To: "chat"})
	rawOut, _ := ps.rpcSessionCreate(context.Background(), "pc1", args)
	_, tok, _ := strings.Cut(rawOut.(SessionCreateReply).URL, "#")

	req := httptest.NewRequest("POST", "/api/vps/pcsession/redeem", strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok)))
	req.Header.Set("Origin", testOrigin)
	req.RemoteAddr = "10.5.0.1:1234"
	w := httptest.NewRecorder()
	lr.mux.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("redeem: %d %s", w.Code, w.Body)
	}
	c := cred{device: deviceCookieValue(w)}

	if wMe := lr.do(c, "GET", "/api/chat/me", ""); wMe.Code != 200 || !strings.Contains(wMe.Body.String(), `"method":"pc_session"`) {
		t.Fatalf("me before expiry: %d %s", wMe.Code, wMe.Body)
	}
	lr.now.Add(11*3600 + 59*60)
	if wMe := lr.do(c, "GET", "/api/chat/me", ""); wMe.Code != 200 {
		t.Fatalf("me at 11h59m: %d", wMe.Code)
	}
	lr.now.Add(120) // 12h01m
	if wMe := lr.do(c, "GET", "/api/chat/me", ""); wMe.Code != 401 {
		t.Fatalf("me after 12h: %d", wMe.Code)
	}
	if len(gone) != 1 {
		t.Fatalf("expected OnCredentialGone on PC session expiry, got %v", gone)
	}
}

func TestPCSessionCreateOnlyOverTunnelWithPCSecret(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	d := app.Deps{
		Cfg:    config.Config{Origin: testOrigin, TunnelPath: config.DefaultTunnelPath, DeviceIdleDays: 180},
		DB:     db,
		Limits: app.DefaultLimits(),
		Now:    func() time.Time { return now },
	}
	// Register chains hooks onto package globals; put them back so a later
	// test's hello does not run this test's closed database.
	prevDefault, prevHello, prevAck, prevGone, prevEnrol := devices.Default, tunnel.OnHello, tunnel.OnAck, tunnel.OnGone, auth.OnAdminEnrolled
	t.Cleanup(func() {
		devices.Default, tunnel.OnHello, tunnel.OnAck, tunnel.OnGone, auth.OnAdminEnrolled = prevDefault, prevHello, prevAck, prevGone, prevEnrol
	})

	mux := http.NewServeMux()
	d.Tunnel = tunnel.Register(mux, d)
	devices.Register(mux, d)
	core := chat.Register(mux, &chat.Env{DB: db, Now: d.Now})
	Register(mux, d, core)

	// Any HTTP attempt without the tunnel returns 404.
	for _, p := range []string{"/api/fam/session/create", "/fam.session.create", "/api/vps/pcsession/create"} {
		req := httptest.NewRequest("POST", p, strings.NewReader(`{"childSid":"S-1","childName":"Ayu"}`))
		req.Header.Set("Origin", testOrigin)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != 404 {
			t.Fatalf("HTTP %s returned %d, want 404", p, w.Code)
		}
	}

	// Register a paired PC secret.
	secret := "pc-secret-test-value"
	if _, err := db.Exec(`INSERT INTO pcs(pc_id, name, secret_hash, created_at) VALUES('pc1','Rumah',?,?)`, store.Hash(secret), now.Unix()); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(mux)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + config.DefaultTunnelPath

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Tunnel dial without PC secret is rejected.
	if _, resp, err := websocket.Dial(ctx, wsURL, nil); err == nil || (resp != nil && resp.StatusCode != 401) {
		t.Fatalf("dial without secret should fail 401: err=%v resp=%v", err, resp)
	}

	// Tunnel dial with PC secret succeeds and can invoke fam.session.create.
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + secret}},
	})
	if err != nil {
		t.Fatalf("dial with secret: %v", err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "done")

	callMsg, _ := json.Marshal(tunnel.Call{
		Type: tunnel.TypeCall,
		ID:   "c-1",
		Op:   "fam.session.create",
		Args: json.RawMessage(`{"childSid":"S-1-5-21-1-2-3-1001","childName":"Ayu","to":"chat"}`),
	})
	if err := ws.Write(ctx, websocket.MessageText, callMsg); err != nil {
		t.Fatal(err)
	}
	_, rawReply, err := ws.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rep tunnel.Reply
	if err := json.Unmarshal(rawReply, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.OK {
		t.Fatalf("tunnel call failed: %+v", rep)
	}
	var scRep SessionCreateReply
	if err := json.Unmarshal(rep.Data, &scRep); err != nil || !strings.HasPrefix(scRep.URL, testOrigin+"/pc#") {
		t.Fatalf("bad reply data: %s", rep.Data)
	}
}
