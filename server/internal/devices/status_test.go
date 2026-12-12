package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

// seed inserts a phone with a known cookie value ("k-"+id) and returns the cookie.
func (e *env) seed(id, child, status string) *http.Cookie {
	e.t.Helper()
	key := "k-" + id
	if _, err := e.db.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, last_seen_at, kind)
		VALUES(?,?,?,?,?,?,?,?, 'phone')`, id, pcID, child, storeHash(key), id, status, e.now.Load(), e.now.Load()); err != nil {
		e.t.Fatal(err)
	}
	return &http.Cookie{Name: CookieName, Value: key}
}

type statusReply struct {
	Status    string `json:"status"`
	ChildName string `json:"childName"`
	CreatedAt int64  `json:"createdAt"`
	Reason    string `json:"reason"`
}

func (e *env) status(c *http.Cookie) statusReply {
	e.t.Helper()
	req := httptest.NewRequest("GET", "/api/vps/link/status", nil)
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		e.t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	var out statusReply
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) pendingLink(ip string) *http.Cookie {
	e.t.Helper()
	rec := e.redeem(e.createToken(sid, true), ip)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"pending"`) {
		e.t.Fatalf("pending redeem: %d %s", rec.Code, rec.Body)
	}
	return cookieOf(rec)
}

func (e *env) deviceID(c *http.Cookie) string {
	e.t.Helper()
	var id string
	if err := e.db.QueryRow(`SELECT device_id FROM devices WHERE key_hash=?`, storeHash(c.Value)).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) statusOf(id string) string {
	var st string
	if err := e.db.QueryRow(`SELECT status FROM devices WHERE device_id=?`, id).Scan(&st); err != nil {
		e.t.Fatal(err)
	}
	return st
}

func TestLinkStatusEachState(t *testing.T) {
	e := newEnv(t)
	if got := e.status(nil).Status; got != "unlinked" {
		t.Fatalf("no cookie: %s", got)
	}
	if got := e.status(&http.Cookie{Name: CookieName, Value: "never-issued"}).Status; got != "unlinked" {
		t.Fatalf("unknown cookie: %s", got)
	}

	// pending: carries the child name and the scan time
	scanned := e.now.Load()
	pend := e.pendingLink("10.0.0.1")
	st := e.status(pend)
	if st.Status != "pending" || st.ChildName != "Budi" || st.CreatedAt != scanned {
		t.Fatalf("pending: %+v", st)
	}

	// declined, with the reason
	if err := e.s.Decline(context.Background(), e.deviceID(pend), "Bukan HP kamu"); err != nil {
		t.Fatal(err)
	}
	st = e.status(pend)
	if st.Status != "declined" || st.Reason != "Bukan HP kamu" || st.ChildName != "Budi" {
		t.Fatalf("declined: %+v", st)
	}

	// declined without a reason has none
	p2 := e.pendingLink("10.0.0.2")
	if err := e.s.Decline(context.Background(), e.deviceID(p2), "  "); err != nil {
		t.Fatal(err)
	}
	if st := e.status(p2); st.Status != "declined" || st.Reason != "" {
		t.Fatalf("declined no reason: %+v", st)
	}

	// superseded: a newer scan replaces the older pending one
	p3 := e.pendingLink("10.0.0.3")
	p4 := e.pendingLink("10.0.0.4")
	if got := e.status(p3).Status; got != "superseded" {
		t.Fatalf("older scan: %s", got)
	}
	if got := e.status(p4).Status; got != "pending" {
		t.Fatalf("newer scan: %s", got)
	}

	// expired: older than PendingDeviceTTL, even before any sweep ran
	e.advance(PendingDeviceTTL + time.Second)
	if got := e.status(p4).Status; got != "expired" {
		t.Fatalf("expired: %s", got)
	}
	if got := e.statusOf(e.deviceID(p4)); got != StatusExpired {
		t.Fatalf("row after status poll: %s", got)
	}

	// active: an approved phone
	e.advance(time.Minute)
	p5 := e.pendingLink("10.0.0.5")
	if err := e.s.Approve(context.Background(), e.deviceID(p5)); err != nil {
		t.Fatal(err)
	}
	if got := e.status(p5).Status; got != "active" {
		t.Fatalf("approved: %s", got)
	}

	// revoked stays "unlinked": nothing to explain
	if err := e.s.Revoke(context.Background(), e.deviceID(p5)); err != nil {
		t.Fatal(err)
	}
	if got := e.status(p5).Status; got != "unlinked" {
		t.Fatalf("revoked: %s", got)
	}
}

func TestSweepMarksExpiredNotRevoked(t *testing.T) {
	e := newEnv(t)
	c := e.pendingLink("10.0.0.1")
	e.advance(PendingDeviceTTL + time.Second)
	if n, err := e.s.SweepPending(context.Background()); err != nil || n != 1 {
		t.Fatalf("sweep n=%d err=%v", n, err)
	}
	if got := e.statusOf(e.deviceID(c)); got != StatusExpired {
		t.Fatalf("status %s", got)
	}
	if got := e.status(c).Status; got != "expired" {
		t.Fatalf("endpoint: %s", got)
	}
}

// A declined, expired or superseded phone is refused exactly like a revoked one,
// on every path that identifies a device, and keeps its cookie for the status screen.
func TestEndedRequestsHaveNoAccess(t *testing.T) {
	e := newEnv(t)
	cases := map[string]string{
		"revoked":    StatusRevoked,
		"declined":   StatusDeclined,
		"expired":    StatusExpired,
		"superseded": StatusSuperseded,
	}
	for name, st := range cases {
		c := e.seed("dev-"+name, sid, st)
		if _, _, ok, _ := e.identify(c); ok {
			t.Errorf("%s: Identify accepted the device", name)
		}
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(c)
		if id := e.s.Compose(req); id.Role != "anon" || id.ChildSid != "" || id.DeviceID != "" {
			t.Errorf("%s: Compose gave %+v", name, id)
		}
		// the page that sends linked visitors home does not do so for these
		w := httptest.NewRecorder()
		req = httptest.NewRequest("GET", "/v/unlinked.html", nil)
		req.AddCookie(c)
		e.mux.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Errorf("%s: unlinked.html %d, want the page", name, w.Code)
		}
		// and none of them is reported as linked
		if got := e.status(c).Status; got == "active" {
			t.Errorf("%s: status endpoint says active", name)
		}
	}
	// the three request-ended states keep the cookie (so the phone can ask), revoked drops it
	for _, name := range []string{"declined", "expired", "superseded"} {
		_, _, _, rec := e.identify(&http.Cookie{Name: CookieName, Value: "k-dev-" + name})
		for _, c := range rec.Result().Cookies() {
			if c.Name == CookieName && c.MaxAge < 0 {
				t.Errorf("%s: Identify cleared the cookie", name)
			}
		}
	}
	_, _, _, rec := e.identify(&http.Cookie{Name: CookieName, Value: "k-dev-revoked"})
	cleared := false
	for _, c := range rec.Result().Cookies() {
		cleared = cleared || (c.Name == CookieName && c.MaxAge < 0)
	}
	if !cleared {
		t.Error("revoked: cookie should be cleared")
	}
	// a device that is declined stays declined: it cannot be approved
	if err := e.s.Approve(context.Background(), "dev-declined"); err == nil {
		t.Error("a declined device was approved")
	}
	if got := e.statusOf("dev-declined"); got != StatusDeclined {
		t.Errorf("declined device became %s", got)
	}
	// an expired pending seen through Identify turns expired and still has no access
	old := e.seed("dev-old-pending", "S-other", StatusPending)
	e.advance(PendingDeviceTTL + time.Second)
	if _, _, ok, _ := e.identify(old); ok {
		t.Error("overdue pending accepted")
	}
	if got := e.statusOf("dev-old-pending"); got != StatusExpired {
		t.Errorf("overdue pending became %s", got)
	}
}

func TestNewPendingSupersedesOlderPending(t *testing.T) {
	e := newEnv(t)
	var superseded []string
	e.s.OnSuperseded = func(_ context.Context, id string) { superseded = append(superseded, id) }
	a := e.pendingLink("10.0.0.1")
	idA := e.deviceID(a)
	b := e.pendingLink("10.0.0.2")
	idB := e.deviceID(b)
	if e.statusOf(idA) != StatusSuperseded || e.statusOf(idB) != StatusPending {
		t.Fatalf("a=%s b=%s", e.statusOf(idA), e.statusOf(idB))
	}
	if len(superseded) != 1 || superseded[0] != idA {
		t.Fatalf("OnSuperseded saw %v", superseded)
	}
	// another child's pending phone is left alone
	other := e.seed("dev-other", "S-other", StatusPending)
	_ = e.pendingLink("10.0.0.3")
	if e.statusOf("dev-other") != StatusPending || e.status(other).Status != "pending" {
		t.Fatal("another child's pending phone was superseded")
	}
	// the third scan in turn replaced the second
	if got := e.statusOf(idB); got != StatusSuperseded {
		t.Fatalf("second scan should now be superseded, is %s", got)
	}
}

func TestApproveClosesOtherPendingPhones(t *testing.T) {
	e := newEnv(t)
	var superseded []string
	e.s.OnSuperseded = func(_ context.Context, id string) { superseded = append(superseded, id) }
	e.seed("p1", sid, StatusPending)
	e.seed("p2", sid, StatusPending)
	e.seed("p3", sid, StatusPending)
	e.seed("other", "S-other", StatusPending)
	if err := e.s.Approve(context.Background(), "p2"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"p1": StatusSuperseded, "p2": StatusActive, "p3": StatusSuperseded, "other": StatusPending} {
		if got := e.statusOf(id); got != want {
			t.Errorf("%s = %s, want %s", id, got, want)
		}
	}
	if len(superseded) != 2 {
		t.Errorf("OnSuperseded saw %v", superseded)
	}
	// approving one that is no longer pending finds nothing
	if err := e.s.Approve(context.Background(), "p1"); err == nil {
		t.Error("a superseded phone was approved")
	}
}

func TestDeclineReasonTrimmedCappedAndReturned(t *testing.T) {
	e := newEnv(t)
	long := "  " + strings.Repeat("é", 250) + "  "
	var hookReason string
	e.s.OnDeclined = func(_ context.Context, _, reason string) { hookReason = reason }
	c := e.pendingLink("10.0.0.1")
	id := e.deviceID(c)
	if err := e.s.Decline(context.Background(), id, long); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := e.db.QueryRow(`SELECT decline_reason FROM devices WHERE device_id=?`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("é", 200)
	if stored != want || hookReason != want {
		t.Fatalf("stored %d runes, hook %d runes", len([]rune(stored)), len([]rune(hookReason)))
	}
	if got := e.status(c); got.Status != "declined" || got.Reason != want {
		t.Fatalf("endpoint: %s reason %d runes", got.Status, len([]rune(got.Reason)))
	}
	// declining twice, or declining a live phone, is not found
	if err := e.s.Decline(context.Background(), id, "x"); err == nil {
		t.Error("second decline accepted")
	}
	e.seed("live", sid, StatusActive)
	if err := e.s.Decline(context.Background(), "live", "x"); err == nil {
		t.Error("declined an active phone")
	}
	if e.statusOf("live") != StatusActive {
		t.Error("active phone changed")
	}
}

func TestRevokeOfPendingPhoneIsADecline(t *testing.T) {
	e := newEnv(t)
	c := e.pendingLink("10.0.0.1")
	if err := e.s.Revoke(context.Background(), e.deviceID(c)); err != nil {
		t.Fatal(err)
	}
	if got := e.status(c); got.Status != "declined" || got.Reason != "" {
		t.Fatalf("%+v", got)
	}
}

func TestLinkResetClearsOnlyEndedRequests(t *testing.T) {
	e := newEnv(t)
	reset := func(c *http.Cookie) (*httptest.ResponseRecorder, bool) {
		req := httptest.NewRequest("POST", "/api/vps/link/reset", nil)
		req.Header.Set("Origin", origin)
		if c != nil {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, req)
		cleared := false
		for _, k := range rec.Result().Cookies() {
			cleared = cleared || (k.Name == CookieName && k.MaxAge < 0)
		}
		return rec, cleared
	}
	for _, st := range []string{StatusDeclined, StatusExpired, StatusSuperseded} {
		if rec, cleared := reset(e.seed("r-"+st, sid, st)); rec.Code != 200 || !cleared {
			t.Errorf("%s: %d cleared=%v", st, rec.Code, cleared)
		}
	}
	for _, st := range []string{StatusPending, StatusActive} {
		if rec, cleared := reset(e.seed("r-"+st, sid, st)); rec.Code != 200 || cleared {
			t.Errorf("%s: %d cleared=%v (must be left alone)", st, rec.Code, cleared)
		}
	}
	// a foreign origin is refused
	req := httptest.NewRequest("POST", "/api/vps/link/reset", nil)
	req.Header.Set("Origin", "https://evil.test")
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("foreign origin: %d", rec.Code)
	}
}

func storeHash(s string) string { return store.Hash(s) }
