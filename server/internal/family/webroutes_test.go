package family

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

const testSW = `import { decide } from './js/swrules.js';
import { BRAND } from './js/brand.js';
const PRECACHE = [];
const VERSION = 'dev';
`

func testSources(id app.Identity) webSources {
	chatFS := fstest.MapFS{
		"sw.js":                {Data: []byte(testSW)},
		"manifest.webmanifest": {Data: []byte(`{"name":"x"}`)},
		"placeholder.txt":      {Data: []byte("p")},
		"js/swrules.js":        {Data: []byte("export const a=1;")},
		"js/brand.js":          {Data: []byte("export const b=1;")},
		"offline.html":         {Data: []byte("<p>off</p>")},
		"icons/icon-192.png":   {Data: []byte("png")},
	}
	famFS := fstest.MapFS{"js/cards.js": {Data: []byte("export const c=1;")}, "placeholder.txt": {Data: []byte("p")}}
	return webSources{
		chatAssets: chatFS, famAssets: famFS,
		chatPage: func() ([]byte, bool) { return []byte("<!doctype html><title>chat</title>"), true },
		pcPage:   func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("pc page")) },
		identify: func(*http.Request) app.Identity { return id },
	}
}

func mountTest(id app.Identity) (*http.ServeMux, *webRoutes) {
	mux := http.NewServeMux()
	return mux, mountWeb(mux, testSources(id))
}

func do(mux http.Handler, path string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestSWAndManifestServedAtRootWithHeaders(t *testing.T) {
	mux, _ := mountTest(app.Identity{})
	sw := do(mux, "/sw.js")
	if sw.Code != 200 || sw.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
		sw.Header().Get("Cache-Control") != "no-cache" || sw.Header().Get("Service-Worker-Allowed") != "/" {
		t.Fatalf("sw.js: %d %v", sw.Code, sw.Header())
	}
	body := sw.Body.String()
	if strings.Contains(body, "'./js/") || !strings.Contains(body, "from '/v/assets/chat/js/swrules.js'") ||
		!strings.Contains(body, "from '/v/assets/chat/js/brand.js'") {
		t.Fatalf("imports were not made absolute:\n%s", body)
	}
	if strings.Contains(body, "VERSION = 'dev'") || strings.Contains(body, "PRECACHE = [];") {
		t.Fatalf("worker placeholders left in:\n%s", body)
	}
	// The imports the worker now names are served, as JavaScript.
	for _, p := range []string{"/v/assets/chat/js/swrules.js", "/v/assets/chat/js/brand.js"} {
		r := do(mux, p)
		if r.Code != 200 || !strings.HasPrefix(r.Header().Get("Content-Type"), "text/javascript") {
			t.Fatalf("%s: %d %s", p, r.Code, r.Header().Get("Content-Type"))
		}
	}
	m := do(mux, "/manifest.webmanifest")
	if m.Code != 200 || m.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("manifest: %d %s", m.Code, m.Header().Get("Content-Type"))
	}
}

func TestPrecacheListMatchesEmbeddedAssets(t *testing.T) {
	mux, wr := mountTest(app.Identity{})
	list := wr.PrecacheList()
	if len(list) == 0 {
		t.Fatal("empty precache list")
	}
	has := map[string]bool{}
	for _, p := range list {
		has[p] = true
		if r := do(mux, p); r.Code != 200 {
			t.Errorf("precache entry %s answers %d", p, r.Code)
		}
		for _, bad := range []string{"/api", "/auth", "/ws", "/sw.js", "placeholder"} {
			if strings.Contains(p, bad) {
				t.Errorf("precache entry %s must not contain %s", p, bad)
			}
		}
		if !strings.HasPrefix(p, "/v/assets/chat/") && !strings.HasPrefix(p, "/v/assets/fam/") {
			t.Errorf("precache entry %s is outside the asset folders", p)
		}
	}
	for _, want := range []string{"/v/assets/chat/offline.html", "/v/assets/chat/js/brand.js", "/v/assets/chat/icons/icon-192.png", "/v/assets/fam/js/cards.js"} {
		if !has[want] {
			t.Errorf("precache lacks %s", want)
		}
	}
	// The list inside the served worker is the same list.
	sw := do(mux, "/sw.js").Body.String()
	for _, p := range list {
		if !strings.Contains(sw, `"`+p+`"`) {
			t.Errorf("worker lacks %s", p)
		}
	}
}

func TestPrecacheVersionChangesWithContent(t *testing.T) {
	_, a := mountTest(app.Identity{})
	src := testSources(app.Identity{})
	src.chatAssets.(fstest.MapFS)["js/brand.js"] = &fstest.MapFile{Data: []byte("export const b=2;")}
	b := mountWeb(http.NewServeMux(), src)
	if a.version == b.version || a.version == "" {
		t.Fatalf("version did not change: %q %q", a.version, b.version)
	}
}

func TestChatPageNeedsAKnownVisitor(t *testing.T) {
	cases := []struct {
		name string
		id   app.Identity
		code int
		to   string
	}{
		{"admin", app.Identity{Role: tunnel.RoleAdmin}, 200, ""},
		{"child", app.Identity{Role: tunnel.RoleChild, ChildSid: "S-1"}, 200, ""},
		{"anon", app.Identity{Role: tunnel.RoleAnon}, 302, "/v/unlinked.html"},
		{"child without sid", app.Identity{Role: tunnel.RoleChild}, 302, "/v/unlinked.html"},
	}
	for _, c := range cases {
		mux, _ := mountTest(c.id)
		r := do(mux, "/chat")
		if r.Code != c.code || r.Header().Get("Location") != c.to || r.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %q %q", c.name, r.Code, r.Header().Get("Location"), r.Header().Get("Cache-Control"))
		}
	}
	mux, _ := mountTest(app.Identity{})
	if r := do(mux, "/pc"); r.Code != 200 {
		t.Fatalf("/pc must be open to anyone holding a token: %d", r.Code)
	}
}

func TestAssetsHaveTypesEtagsAndNoPlaceholder(t *testing.T) {
	mux, _ := mountTest(app.Identity{})
	r := do(mux, "/v/assets/chat/icons/icon-192.png")
	if r.Header().Get("Content-Type") != "image/png" || r.Header().Get("ETag") == "" {
		t.Fatalf("%v", r.Header())
	}
	if r2 := do(mux, "/v/assets/chat/icons/icon-192.png", "If-None-Match", r.Header().Get("ETag")); r2.Code != 304 {
		t.Fatalf("etag: %d", r2.Code)
	}
	for _, p := range []string{"/v/assets/chat/placeholder.txt", "/v/assets/fam/placeholder.txt", "/v/assets/chat/nope.js", "/v/assets/chat/../fam/js/cards.js", "/v/assets/chat/"} {
		if r := do(mux, p); r.Code == 200 && !strings.Contains(p, "..") {
			t.Errorf("%s answered 200", p)
		}
	}
	if r := do(mux, "/v/assets/fam/js/cards.js"); r.Code != 200 {
		t.Fatalf("fam asset: %d", r.Code)
	}
}

func TestRealEmbeddedTreesBuild(t *testing.T) {
	wr := mountWeb(http.NewServeMux(), defaultWebSources())
	if wr.swSource == nil || wr.manifest == nil {
		t.Fatal("the embedded worker or manifest is missing")
	}
	for _, p := range wr.PrecacheList() {
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/auth/") || strings.HasPrefix(p, "/ws/") || !strings.HasPrefix(p, "/v/assets/") {
			t.Errorf("bad precache entry %s", p)
		}
	}
}

func TestShellFileSkipsWorkerPlaceholderAndLicences(t *testing.T) {
	for p, want := range map[string]bool{
		"js/qr.js": true, "js/qrcode.js": true, "sw.js": false, "placeholder.txt": false,
		"js/qrcode.LICENSE.txt": false, ".hidden": false,
	} {
		if got := shellFile(p); got != want {
			t.Errorf("shellFile(%q) = %v, want %v", p, got, want)
		}
	}
}
