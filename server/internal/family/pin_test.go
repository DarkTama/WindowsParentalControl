package family

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/darktama/parentalcontrol/server/internal/devices"
)

func unlockCookieOf(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == UnlockCookie {
			return c
		}
	}
	return nil
}

func TestPinSetValidationAndHashing(t *testing.T) {
	var logBuf bytes.Buffer
	lr := newLinkRig(t, true)
	lr.core.Env().Log = slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	adm := cred{admin: lr.admin()}
	lr.children(sidA, sidB)
	lr.hello()
	devA := cred{device: lr.device("dev-a", sidA, KindPhone, "active", nil)}
	pidA := lr.person(RoleChild, sidA)
	pidB := lr.person(RoleChild, sidB)

	// Child cannot set PIN.
	if w := lr.do(devA, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":"4829"}`, pidA)); w.Code != 403 {
		t.Fatalf("child set pin: %d", w.Code)
	}

	// Bad PIN lengths / formats -> 400.
	for _, bad := range []string{"", "123", "1234567", "12ab", " 1234"} {
		if w := lr.do(adm, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":%q}`, pidA, bad)); w.Code != 400 {
			t.Fatalf("bad pin %q: got %d, want 400", bad, w.Code)
		}
	}

	// Valid 4-digit PIN for A and B (same PIN, must use different per-row salts).
	if w := lr.do(adm, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":"4829"}`, pidA)); w.Code != 200 {
		t.Fatalf("set pin A: %d %s", w.Code, w.Body)
	}
	if w := lr.do(adm, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":"4829"}`, pidB)); w.Code != 200 {
		t.Fatalf("set pin B: %d %s", w.Code, w.Body)
	}

	var hashA, hashB string
	lr.db.QueryRow(`SELECT pin_hash FROM chat_person_pref WHERE person_id=?`, pidA).Scan(&hashA)
	lr.db.QueryRow(`SELECT pin_hash FROM chat_person_pref WHERE person_id=?`, pidB).Scan(&hashB)
	if !strings.HasPrefix(hashA, "$argon2id$") || hashA == hashB {
		t.Fatalf("hashes must be argon2id with per-row salt: A=%q B=%q", hashA, hashB)
	}

	// Plaintext PIN must never appear in database bytes or logs.
	lr.db.Exec(`PRAGMA wal_checkpoint(FULL)`)
	for _, f := range []string{lr.db.Path, lr.db.Path + "-wal"} {
		b, err := os.ReadFile(f)
		if err == nil && bytes.Contains(b, []byte("4829")) {
			t.Fatalf("plaintext PIN found in %s", f)
		}
	}
	if strings.Contains(logBuf.String(), "4829") {
		t.Fatalf("plaintext PIN found in logs: %s", logBuf.String())
	}
}

func TestPinLockAfterFiveWrongAcrossDevices(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()
	pidA := lr.person(RoleChild, sidA)
	dev1 := cred{device: lr.device("dev-1", sidA, KindPhone, "active", nil)}
	dev2 := cred{device: lr.device("dev-2", sidA, KindPC, "active", lr.now.Load()+3600)}

	if w := lr.do(adm, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":"246810"}`, pidA)); w.Code != 200 {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}

	// 3 wrong tries on device 1, 2 wrong tries on device 2 -> 5th locks across all devices.
	for i := 0; i < 3; i++ {
		if w := lr.do(dev1, "POST", "/api/chat/pin/unlock", `{"pin":"0000"}`); w.Code != 403 {
			t.Fatalf("try %d on dev1: %d %s", i+1, w.Code, w.Body)
		}
	}
	if w := lr.do(dev2, "POST", "/api/chat/pin/unlock", `{"pin":"0000"}`); w.Code != 403 {
		t.Fatalf("try 4 on dev2: %d %s", w.Code, w.Body)
	}
	if w := lr.do(dev2, "POST", "/api/chat/pin/unlock", `{"pin":"0000"}`); w.Code != 429 || !strings.Contains(w.Body.String(), "pin_locked") {
		t.Fatalf("try 5 on dev2: %d %s", w.Code, w.Body)
	}

	// Correct PIN on device 1 is also locked.
	if w := lr.do(dev1, "POST", "/api/chat/pin/unlock", `{"pin":"246810"}`); w.Code != 429 {
		t.Fatalf("locked on dev1: %d %s", w.Code, w.Body)
	}

	// 14m59s -> still locked.
	lr.now.Add(14*60 + 59)
	if w := lr.do(dev1, "POST", "/api/chat/pin/unlock", `{"pin":"246810"}`); w.Code != 429 {
		t.Fatalf("still locked at 14m59s: %d", w.Code)
	}

	// 15m01s -> unlocked.
	lr.now.Add(2)
	if w := lr.do(dev1, "POST", "/api/chat/pin/unlock", `{"pin":"246810"}`); w.Code != 200 || unlockCookieOf(w) == nil {
		t.Fatalf("after 15m lock: %d %s", w.Code, w.Body)
	}

	// Lock again, then admin reset-lock unlocks immediately.
	for i := 0; i < 5; i++ {
		lr.do(dev2, "POST", "/api/chat/pin/unlock", `{"pin":"9999"}`)
	}
	if w := lr.do(dev2, "POST", "/api/chat/pin/unlock", `{"pin":"246810"}`); w.Code != 429 {
		t.Fatalf("expected lock: %d", w.Code)
	}
	if w := lr.do(adm, "POST", "/api/chat/pin/reset-lock", fmt.Sprintf(`{"personId":%d}`, pidA)); w.Code != 200 {
		t.Fatalf("reset-lock: %d %s", w.Code, w.Body)
	}
	if w := lr.do(dev2, "POST", "/api/chat/pin/unlock", `{"pin":"246810"}`); w.Code != 200 {
		t.Fatalf("unlock after reset-lock: %d %s", w.Code, w.Body)
	}
}

func TestPinGatesChildRoutesButNotAdmin(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA, sidB)
	lr.hello()
	pidA := lr.person(RoleChild, sidA)
	devA := cred{device: lr.device("dev-a", sidA, KindPhone, "active", nil)}
	devB := cred{device: lr.device("dev-b", sidB, KindPhone, "active", nil)}

	var groupID int64
	lr.db.QueryRow(`SELECT id FROM chat_conv WHERE key='family'`).Scan(&groupID)

	if w := lr.do(adm, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":"5555"}`, pidA)); w.Code != 200 {
		t.Fatalf("set pin: %d %s", w.Code, w.Body)
	}

	// Every child chat route answers 423 pin_required for Child A.
	gatedRoutes := [][3]string{
		{"GET", "/api/chat/me", ""},
		{"GET", fmt.Sprintf("/api/chat/msgs?conv=%d", groupID), ""},
		{"POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"hi"}`, groupID)},
		{"POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":1}`, groupID)},
		{"POST", "/api/chat/delete", `{"msgId":1}`},
		{"POST", "/api/chat/images", `{}`},
		{"GET", "/api/chat/img/0123456789abcdef0123456789abcdef", ""},
		{"GET", "/api/chat/push/key", ""},
	}
	for _, rt := range gatedRoutes {
		w := lr.do(devA, rt[0], rt[1], rt[2])
		if w.Code != 423 || !strings.Contains(w.Body.String(), "pin_required") {
			t.Errorf("locked child %s %s: got %d %s, want 423 pin_required", rt[0], rt[1], w.Code, w.Body)
		}
	}

	// Verify Authenticate itself sets NeedsPin=true.
	reqAuth := httptest.NewRequest("GET", "/api/chat/me", nil)
	reqAuth.AddCookie(&http.Cookie{Name: devices.CookieName, Value: devA.device})
	if pr, ok := lr.core.Env().Authenticate(reqAuth); !ok || !pr.NeedsPin {
		t.Fatalf("Authenticate expected ok=true NeedsPin=true, got ok=%v pr=%+v", ok, pr)
	}

	// Child B (no PIN) and Admin are unaffected.
	if w := lr.do(devB, "GET", "/api/chat/me", ""); w.Code != 200 {
		t.Fatalf("child B without PIN: %d %s", w.Code, w.Body)
	}
	if w := lr.do(adm, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-adm1","body":"halo"}`, groupID)); w.Code != 200 {
		t.Fatalf("admin send while child PIN set: %d %s", w.Code, w.Body)
	}

	// Unlock Child A.
	wUnlock := lr.do(devA, "POST", "/api/chat/pin/unlock", `{"pin":"5555"}`)
	if wUnlock.Code != 200 {
		t.Fatalf("unlock: %d %s", wUnlock.Code, wUnlock.Body)
	}
	uc := unlockCookieOf(wUnlock)
	if uc == nil || !uc.HttpOnly || !uc.Secure || uc.SameSite != http.SameSiteStrictMode {
		t.Fatalf("bad unlock cookie: %+v", uc)
	}

	doUnlocked := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: devices.CookieName, Value: devA.device})
		req.AddCookie(uc)
		if method != "GET" {
			req.Header.Set("Origin", testOrigin)
		}
		w := httptest.NewRecorder()
		lr.mux.ServeHTTP(w, req)
		return w
	}

	if w := doUnlocked("GET", "/api/chat/me", ""); w.Code != 200 {
		t.Fatalf("unlocked child me: %d %s", w.Code, w.Body)
	}
	if w := doUnlocked("POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0002","body":"halo"}`, groupID)); w.Code != 200 {
		t.Fatalf("unlocked child send: %d %s", w.Code, w.Body)
	}

	// Admin changes PIN -> existing unlock cookie is invalidated immediately.
	if w := lr.do(adm, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":"6666"}`, pidA)); w.Code != 200 {
		t.Fatalf("change pin: %d", w.Code)
	}
	if w := doUnlocked("GET", "/api/chat/me", ""); w.Code != 423 {
		t.Fatalf("old unlock cookie must fail after PIN change: %d", w.Code)
	}

	// Admin clears PIN -> child no longer gated.
	if w := lr.do(adm, "POST", "/api/chat/pin/clear", fmt.Sprintf(`{"personId":%d}`, pidA)); w.Code != 200 {
		t.Fatalf("clear pin: %d", w.Code)
	}
	if w := lr.do(devA, "GET", "/api/chat/me", ""); w.Code != 200 {
		t.Fatalf("after clear pin: %d", w.Code)
	}
	var statusResp struct {
		Children []struct {
			PersonID int64 `json:"personId"`
			HasPin   bool  `json:"hasPin"`
		} `json:"children"`
	}
	wSt := lr.do(adm, "GET", "/api/chat/pin/status", "")
	if wSt.Code != 200 || json.Unmarshal(wSt.Body.Bytes(), &statusResp) != nil || len(statusResp.Children) != 2 || statusResp.Children[0].HasPin {
		t.Fatalf("pin status: %d %s", wSt.Code, wSt.Body)
	}
}

func TestUnlockCookieIdleExpiry(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()
	pidA := lr.person(RoleChild, sidA)
	devA := cred{device: lr.device("dev-a", sidA, KindPhone, "active", nil)}

	lr.do(adm, "POST", "/api/chat/pin/set", fmt.Sprintf(`{"personId":%d,"pin":"1234"}`, pidA))
	wUnlock := lr.do(devA, "POST", "/api/chat/pin/unlock", `{"pin":"1234"}`)
	uc := unlockCookieOf(wUnlock)
	if uc == nil {
		t.Fatal("missing unlock cookie")
	}

	getMe := func() int {
		req := httptest.NewRequest("GET", "/api/chat/me", nil)
		req.AddCookie(&http.Cookie{Name: devices.CookieName, Value: devA.device})
		req.AddCookie(uc)
		w := httptest.NewRecorder()
		lr.mux.ServeHTTP(w, req)
		return w.Code
	}

	// Activity at +20m keeps the session alive past +30m from start.
	lr.now.Add(20 * 60)
	if code := getMe(); code != 200 {
		t.Fatalf("at +20m: %d", code)
	}
	lr.now.Add(20 * 60) // +40m total, 20m since last activity
	if code := getMe(); code != 200 {
		t.Fatalf("at +40m (20m idle): %d", code)
	}

	// Idle for 30m + 1s -> expires -> 423 pin_required.
	lr.now.Add(30*60 + 1)
	if code := getMe(); code != 423 {
		t.Fatalf("after 30m1s idle: %d, want 423", code)
	}
}
