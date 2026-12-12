package family

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

func TestSettingsOpStoresFlagAndTemplate(t *testing.T) {
	fr := newFamRig(t)
	ctx := context.Background()
	if !ChatEnabled(fr.db) {
		t.Fatal("chat must start on: an install that never touched the switch has chat")
	}
	call := func(js string) error {
		_, err := fr.svc.handleSettingsOp(ctx, "pc", json.RawMessage(js))
		return err
	}
	if err := call(`{"chatEnabled":true,"dayoffTemplate":{"minutes":360,"start":"08:30","end":"21:00"}}`); err != nil {
		t.Fatal(err)
	}
	if !ChatEnabled(fr.db) {
		t.Fatal("flag not stored")
	}
	if got := fr.svc.dayOffTemplate(ctx); got.Minutes != 360 || got.Start != "08:30" || got.End != "21:00" {
		t.Fatalf("template %+v", got)
	}
	// A call without a field leaves that setting alone.
	if err := call(`{"dayoffTemplate":{"minutes":120,"start":"09:00","end":"20:00"}}`); err != nil {
		t.Fatal(err)
	}
	if !ChatEnabled(fr.db) {
		t.Fatal("flag was reset by a call that did not carry it")
	}
	// Bad values are refused and change nothing.
	for _, bad := range []string{`{"dayoffTemplate":{"minutes":0,"start":"09:00","end":"20:00"}}`,
		`{"dayoffTemplate":{"minutes":60,"start":"9","end":"20:00"}}`,
		`{"dayoffTemplate":{"minutes":60,"start":"20:00","end":"09:00"}}`, `not json`} {
		if err := call(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if got := fr.svc.dayOffTemplate(ctx); got.Minutes != 120 {
		t.Fatalf("a refused call changed the template: %+v", got)
	}
	if err := call(`{"chatEnabled":false}`); err != nil || ChatEnabled(fr.db) {
		t.Fatalf("turning chat off: %v", err)
	}
}

func TestAdminSettingsRouteForwardsToThePCAndKeepsItsAnswer(t *testing.T) {
	fr, adm, a, _ := readyFam(t)
	var got []map[string]any
	var path string
	fr.tun.forwardFn = func(_ context.Context, r app.Req) (app.Res, error) {
		path = r.Path
		var b map[string]any
		json.Unmarshal(r.Body, &b)
		got = append(got, b)
		return app.Res{Status: 200, Body: []byte(`{"success":true}`)}, nil
	}
	// A child may neither read nor change them.
	if w := fr.do(a, "POST", "/api/fam/settings", `{"chatEnabled":true}`); w.Code != 403 {
		t.Fatalf("child post: %d", w.Code)
	}
	if w := fr.do(a, "GET", "/api/fam/settings", ""); w.Code != 403 {
		t.Fatalf("child get: %d", w.Code)
	}
	w := fr.do(adm, "POST", "/api/fam/settings", `{"chatEnabled":true,"dayoffTemplate":{"minutes":300,"start":"08:00","end":"20:00"}}`)
	if w.Code != 200 {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	if path != "/api/admin/settings" || len(got) != 1 || got[0]["chatEnabled"] != true {
		t.Fatalf("PC call: %s %v", path, got)
	}
	if !ChatEnabled(fr.db) || fr.svc.dayOffTemplate(context.Background()).Minutes != 300 {
		t.Fatal("values not kept after the PC accepted them")
	}
	var v settingsView
	json.Unmarshal(fr.do(adm, "GET", "/api/fam/settings", "").Body.Bytes(), &v)
	if !v.ChatEnabled || v.DayoffTemplate.Start != "08:00" {
		t.Fatalf("get: %+v", v)
	}

	// Bad input never reaches the PC.
	for _, bad := range []string{`{}`, `{"dayoffTemplate":{"minutes":0,"start":"08:00","end":"20:00"}}`, `{"dayoffTemplate":{"minutes":60,"start":"20:00","end":"08:00"}}`} {
		if w := fr.do(adm, "POST", "/api/fam/settings", bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if len(got) != 1 {
		t.Fatalf("a bad request was forwarded: %d calls", len(got))
	}

	// The PC refuses: nothing is kept.
	fr.tun.forwardFn = func(context.Context, app.Req) (app.Res, error) {
		return app.Res{Status: 400, Body: []byte(`{"error":"no"}`)}, nil
	}
	if w := fr.do(adm, "POST", "/api/fam/settings", `{"chatEnabled":false}`); w.Code != 400 || !ChatEnabled(fr.db) {
		t.Fatalf("refused: %d chat=%v", w.Code, ChatEnabled(fr.db))
	}

	// Tunnel down: pc_offline, nothing changes.
	fr.tun.online.Store(false)
	w = fr.do(adm, "POST", "/api/fam/settings", `{"chatEnabled":false}`)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"pc_offline"`) || !ChatEnabled(fr.db) {
		t.Fatalf("offline: %d %s", w.Code, w.Body)
	}
}

func TestSettingsOpStoresTheAdminLanguageAndPagesGetIt(t *testing.T) {
	fr := newFamRig(t)
	ctx := context.Background()
	t.Cleanup(func() { app.SetDefaultLang("id") })
	if _, err := fr.svc.handleSettingsOp(ctx, "pc", json.RawMessage(`{"language":"fr"}`)); err == nil {
		t.Fatal("an unknown language was accepted")
	}
	if _, err := fr.svc.handleSettingsOp(ctx, "pc", json.RawMessage(`{"language":"en"}`)); err != nil {
		t.Fatal(err)
	}
	app.SetDefaultLang("id")
	LoadLanguage(fr.db) // as at start: the stored value comes back
	if app.DefaultLang() != "en" {
		t.Fatalf("stored language not loaded: %q", app.DefaultLang())
	}
	h := app.SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/chat", nil))
	if c := w.Header().Get("Set-Cookie"); !strings.Contains(c, app.LangCookie+"=en") || strings.Contains(strings.ToLower(c), "httponly") {
		t.Fatalf("pages must get a script-readable language cookie, got %q", c)
	}
	if w.Header().Get("Cloudflare-CDN-Cache-Control") != "no-store" {
		t.Fatal("a CDN must not keep copies")
	}
	r := httptest.NewRequest("GET", "/chat", nil)
	r.AddCookie(&http.Cookie{Name: app.LangCookie, Value: "en"})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatal("the cookie is not resent when the browser already has it")
	}
}

// The store has one connection. The admin settings read used to call the family
// policy (which queries the database) while its rows still held that connection,
// and the whole server hung the first time an admin opened the chat settings.
func TestAdminChatSettingsDoNotDeadlockTheStore(t *testing.T) {
	fr, adm, _, _ := readyFam(t)
	done := make(chan int, 1)
	go func() { done <- fr.do(adm, "GET", "/api/chat/admin/settings", "").Code }()
	select {
	case code := <-done:
		if code != 200 {
			t.Fatalf("admin settings → %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("GET /api/chat/admin/settings hung: the store's only connection is held")
	}
}

func TestAdminNameIsStoredRenamesThePersonAndIsValidated(t *testing.T) {
	fr, adm, _, _ := readyFam(t)
	ctx := context.Background()
	personName := func() string {
		var n string
		if err := fr.db.QueryRow(`SELECT display_name FROM chat_person WHERE role=? AND ref IS NULL`, RoleAdmin).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if AdminName(fr.db) != "Admin" {
		t.Fatalf("default %q", AdminName(fr.db))
	}
	call := func(js string) error {
		_, err := fr.svc.handleSettingsOp(ctx, "pc", json.RawMessage(js))
		return err
	}
	if err := call(`{"adminName":"  Eka Pratama "}`); err != nil {
		t.Fatal(err)
	}
	if AdminName(fr.db) != "Eka Pratama" || personName() != "Eka Pratama" {
		t.Fatalf("stored %q, person %q", AdminName(fr.db), personName())
	}
	for _, bad := range []string{`{"adminName":""}`, `{"adminName":"   "}`, `{"adminName":"` + strings.Repeat("x", 41) + `"}`, `{"adminName":"a\u0007b"}`} {
		if err := call(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if AdminName(fr.db) != "Eka Pratama" {
		t.Fatal("a refused name changed the stored one")
	}
	// A call that carries no name leaves it alone.
	if err := call(`{"chatEnabled":true}`); err != nil || AdminName(fr.db) != "Eka Pratama" {
		t.Fatalf("name lost: %v", err)
	}
	// The admin page reads it back, and the ready meta carries it for the chat pages.
	var v settingsView
	json.Unmarshal(fr.do(adm, "GET", "/api/fam/settings", "").Body.Bytes(), &v)
	if v.AdminName != "Eka Pratama" {
		t.Fatalf("get: %+v", v)
	}
}
