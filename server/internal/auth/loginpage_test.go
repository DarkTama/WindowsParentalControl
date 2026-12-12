package auth

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/darktama/parentalcontrol/server/internal/web"
)

// Every page under /v/ for an anonymous visitor and for a signed-in admin:
// the login page must never show the passkey button again to an admin.
func TestVPagesPerVisitor(t *testing.T) {
	e := newEnv(t)
	admin := e.enrolAndLogin(false)
	pages, _ := fs.Glob(web.FS(), "pages/*.html")
	if len(pages) == 0 {
		t.Fatal("no pages")
	}
	for _, p := range pages {
		path := "/v/" + strings.TrimPrefix(p, "pages/")
		if w := e.do("GET", path, nil); w.Code != 200 {
			t.Errorf("anon %s: %d", path, w.Code)
		}
		w := e.do("GET", path, nil, admin)
		want, loc := 200, ""
		if path == "/v/login.html" {
			want, loc = 303, "/admin"
		}
		if w.Code != want || w.Header().Get("Location") != loc {
			t.Errorf("admin %s: %d %q", path, w.Code, w.Header().Get("Location"))
		}
	}
}

func TestLoginPageFollowsSafeNextOnly(t *testing.T) {
	e := newEnv(t)
	admin := e.enrolAndLogin(false)
	cases := map[string]string{
		"/admin/settings":           "/admin/settings",
		"//evil.example":            "/admin",
		"https://evil.example/":     "/admin",
		`/\evil.example`:            "/admin",
		"/v/login.html?next=/admin": "/admin",
	}
	for next, want := range cases {
		w := e.do("GET", "/v/login.html?next="+urlq(next), nil, admin)
		if w.Code != 303 || w.Header().Get("Location") != want {
			t.Errorf("next %q: %d %q", next, w.Code, w.Header().Get("Location"))
		}
	}
	// An expired or missing session still gets the page.
	if w := e.do("GET", "/v/login.html?next=/admin", nil); w.Code != 200 {
		t.Fatalf("anon: %d", w.Code)
	}
}

func urlq(s string) string {
	return strings.NewReplacer("%", "%25", "&", "%26", "?", "%3F", "#", "%23", "\\", "%5C", "=", "%3D").Replace(s)
}
