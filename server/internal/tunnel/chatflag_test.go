package tunnel

import (
	"net/http"
	"testing"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

func TestRootRoutesByVisitorWithChatEnabled(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)
	t.Cleanup(func() { ChatEnabled = nil })

	cases := []struct {
		name    string
		id      app.Identity
		path    string
		on, off string
	}{
		{"anon", app.Identity{Role: RoleAnon}, "/", "/v/unlinked.html", "/v/unlinked.html"},
		{"admin", app.Identity{Role: RoleAdmin}, "/", "/chat", "/admin"},
		{"phone child", app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d1"}, "/", "/chat", "/request"},
		{"pc session", app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "pc1"}, "/", "/chat", "/request"},
		{"child without sid", app.Identity{Role: RoleChild}, "/", "/v/unlinked.html", "/v/unlinked.html"},
		{"push click keeps the query", app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d1"}, "/?conv=42", "/chat?conv=42", "/request?conv=42"},
	}
	for _, flag := range []bool{true, false} {
		ChatEnabled = func() bool { return flag }
		for _, c := range cases {
			id := c.id
			Identify = func(*http.Request) app.Identity { return id }
			want := c.off
			if flag {
				want = c.on
			}
			if c.path == "/?conv=42" && !flag {
				want = "/request" // P4 keeps its targets and has no use for the query
			}
			r, _ := e.get(c.path, nil)
			if r.StatusCode != 302 || r.Header.Get("Location") != want {
				t.Fatalf("flag=%v %s: %d %s, want 302 %s", flag, c.name, r.StatusCode, r.Header.Get("Location"), want)
			}
		}
	}
	if n := len(pc.seen()); n != 0 {
		t.Fatalf("/ must not be forwarded, pc saw %d", n)
	}
}

func TestRequestPageRedirectsToChatWhenEnabled(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)
	t.Cleanup(func() { ChatEnabled = nil })
	Identify = func(*http.Request) app.Identity {
		return app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d1"}
	}

	ChatEnabled = func() bool { return true }
	if r, _ := e.get("/request", nil); r.StatusCode != 302 || r.Header.Get("Location") != "/chat" {
		t.Fatalf("/request with chat on: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	before := len(pc.seen())
	if r, _ := e.get("/api/request/state", nil); r.StatusCode != 200 {
		t.Fatalf("API route must keep forwarding: %d", r.StatusCode)
	}
	if len(pc.seen()) != before+1 {
		t.Fatal("API call did not reach the PC")
	}

	ChatEnabled = func() bool { return false }
	if r, _ := e.get("/request", nil); r.StatusCode != 200 {
		t.Fatalf("/request with chat off must forward: %d", r.StatusCode)
	}

	// An unlinked visitor still lands on the unlinked page, chat or not.
	ChatEnabled = func() bool { return true }
	Identify = func(*http.Request) app.Identity { return app.Identity{Role: RoleAnon} }
	if r, _ := e.get("/request", nil); r.Header.Get("Location") != "/v/unlinked.html" {
		t.Fatalf("anon on /request: %s", r.Header.Get("Location"))
	}
	// And an admin on /request still goes to /admin.
	Identify = asAdmin
	if r, _ := e.get("/request", nil); r.Header.Get("Location") != "/admin" {
		t.Fatalf("admin on /request: %s", r.Header.Get("Location"))
	}
}

func TestAdminNeverSeesChildPickerAndChildNeverGetsAdminRoutes(t *testing.T) {
	e := newEnv(t, nil)
	e.pairPC()
	pc := &fakePC{ws: e.connect()}
	pc.serve(t, okRes)
	ChatEnabled = func() bool { return true }
	t.Cleanup(func() { ChatEnabled = nil })

	Identify = asAdmin
	if r, _ := e.get("/request", nil); r.Header.Get("Location") != "/admin" {
		t.Fatalf("admin on /request: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if r, _ := e.get("/api/request/state", nil); r.StatusCode != 403 {
		t.Fatalf("admin on the child API: %d", r.StatusCode)
	}

	Identify = func(*http.Request) app.Identity {
		return app.Identity{Role: RoleChild, ChildSid: "S-1", DeviceID: "d1"}
	}
	before := len(pc.seen())
	if r, _ := e.get("/admin", nil); r.StatusCode != 302 || r.Header.Get("Location") != "/v/login.html?next=%2Fadmin" {
		t.Fatalf("child on /admin: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if r, _ := e.get("/api/admin/dashboard", nil); r.StatusCode != 401 {
		t.Fatalf("child on the admin API: %d", r.StatusCode)
	}
	if len(pc.seen()) != before {
		t.Fatal("an admin route reached the PC for a child")
	}
}
