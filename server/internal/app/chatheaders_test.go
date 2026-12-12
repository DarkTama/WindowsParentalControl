package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

func csp(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec.Header().Get("Content-Security-Policy")
}

func TestChatPagesGetTheirCSPAndOthersKeepDefault(t *testing.T) {
	h := Handler(Deps{Cfg: config.Config{Domain: "pc.test"}}, http.NewServeMux())
	for _, p := range []string{"/chat", "/pc", "/sw.js", "/manifest.webmanifest", "/v/assets/chat/js/x.js", "/v/assets/fam/js/x.js"} {
		got := csp(t, h, p)
		for _, want := range []string{"default-src 'self'", "img-src 'self' blob: data:", "connect-src 'self' wss://pc.test",
			"worker-src 'self'", "manifest-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: CSP %q lacks %q", p, got, want)
			}
		}
		if strings.Contains(got, "unsafe") {
			t.Errorf("%s: CSP must not allow inline code: %q", p, got)
		}
	}
	for _, p := range []string{"/v/login.html", "/v/unlinked.html", "/v/assets/js/i18n.js", "/healthz", "/admin", "/request", "/api/chat/msgs"} {
		if got := csp(t, h, p); got != "default-src 'self'" {
			t.Errorf("%s: CSP %q, want the default", p, got)
		}
	}
}

func TestImageResponsesAreSandboxed(t *testing.T) {
	h := Handler(Deps{}, http.NewServeMux())
	if got := csp(t, h, "/api/chat/img/abc"); got != "default-src 'none'; sandbox" {
		t.Fatalf("image CSP %q", got)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/chat/img/abc", nil))
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff missing on images")
	}
}

func healthDeps(t *testing.T, dir string) Deps {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return Deps{DB: db, Cfg: config.Config{DataDir: dir}}
}

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", target, nil)
	req.RemoteAddr = "203.0.113.9:1234"
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthzDeepFailsOnBrokenDBOrReadOnlyVolume(t *testing.T) {
	dir := t.TempDir()
	d := healthDeps(t, dir)
	h := Handler(d, http.NewServeMux())
	if rec := get(h, "/healthz"); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Fatalf("plain: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(h, "/healthz?deep=1"); rec.Code != 200 {
		t.Fatalf("deep on a healthy server: %d %q", rec.Code, rec.Body.String())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".healthz-*")); len(left) != 0 {
		t.Fatalf("probe file left behind: %v", left)
	}

	// Volume unusable: the data directory is gone (a read-only mount fails the same way).
	gone := filepath.Join(dir, "missing")
	hd := Handler(Deps{DB: d.DB, Cfg: config.Config{DataDir: gone}}, http.NewServeMux())
	rec := get(hd, "/healthz?deep=1")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "unhealthy disk") {
		t.Fatalf("disk: %d %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), gone) || strings.Contains(rec.Body.String(), os.TempDir()) {
		t.Fatalf("body leaks a path: %q", rec.Body.String())
	}
	if rec := get(hd, "/healthz"); rec.Code != 200 {
		t.Fatalf("plain healthz must stay ok: %d", rec.Code)
	}

	// Broken database.
	d.DB.Close()
	rec = get(h, "/healthz?deep=1")
	if rec.Code != 503 || strings.TrimSpace(rec.Body.String()) != "unhealthy db" {
		t.Fatalf("db: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(h, "/healthz"); rec.Code != 200 {
		t.Fatalf("plain healthz must stay ok: %d", rec.Code)
	}
}

func TestHealthzDeepIsRateLimited(t *testing.T) {
	h := Handler(healthDeps(t, t.TempDir()), http.NewServeMux())
	var limited bool
	for i := 0; i < 40; i++ {
		rec := get(h, "/healthz?deep=1")
		if rec.Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("40 deep checks in a row were not limited")
	}
	if rec := get(h, "/healthz"); rec.Code != 200 {
		t.Fatalf("plain healthz is not limited: %d", rec.Code)
	}
}
