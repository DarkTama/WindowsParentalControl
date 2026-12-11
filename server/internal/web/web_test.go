package web

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const wwwroot = "../../../src/ParentalControl.Service/wwwroot/css/"

func TestSharedCSSMatchesPC(t *testing.T) {
	for _, n := range []string{"tokens.css", "base.css"} {
		pc, err := os.ReadFile(filepath.Join(wwwroot, n))
		if err != nil {
			t.Fatal(err)
		}
		mine, _ := files.ReadFile("assets/css/" + n)
		if !bytes.Equal(pc, mine) {
			t.Errorf("%s differs from the PC copy; run scripts/sync-assets.ps1", n)
		}
	}
}

func TestI18nKeysMatchAndPagesUseKnownKeys(t *testing.T) {
	load := func(l string) map[string]string {
		b, _ := files.ReadFile("assets/i18n/" + l + ".json")
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	id, en := load("id"), load("en")
	for k := range id {
		if _, ok := en[k]; !ok {
			t.Errorf("key %q missing in en.json", k)
		}
	}
	for k := range en {
		if _, ok := id[k]; !ok {
			t.Errorf("key %q missing in id.json", k)
		}
	}
	re := regexp.MustCompile(`data-i18n(?:-placeholder)?="([^"]+)"`)
	reJS := regexp.MustCompile(`'((?:login|enroll)\.[a-z_]+)'`)
	fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !(strings.HasSuffix(p, ".html") || strings.HasSuffix(p, ".js")) {
			return nil
		}
		b, _ := files.ReadFile(p)
		for _, m := range append(re.FindAllStringSubmatch(string(b), -1), reJS.FindAllStringSubmatch(string(b), -1)...) {
			if _, ok := id[m[1]]; !ok {
				t.Errorf("%s uses unknown key %q", p, m[1])
			}
		}
		return nil
	})
}

func TestPagesHaveNoInlineScriptOrHandlers(t *testing.T) {
	fs.WalkDir(files, "pages", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := files.ReadFile(p)
		s := strings.ToLower(string(b))
		if regexp.MustCompile(`<script(?:[^>]*)>\s*[^<\s]`).MatchString(s) || strings.Contains(s, " style=") || regexp.MustCompile(`\son[a-z]+=`).MatchString(s) || strings.Contains(s, "<style") {
			t.Errorf("%s has inline script or style", p)
		}
		return nil
	})
}

func TestMountServesPagesAndAssets(t *testing.T) {
	mux := http.NewServeMux()
	Mount(mux)
	for path, want := range map[string]int{
		"/v/login.html": 200, "/v/enroll.html": 200, "/v/nope.html": 404, "/v/assets/js/webauthn.js": 200,
		"/v/assets/css/tokens.css": 200, "/v/assets/../pages/login.html": 404, "/v/assets/": 404, "/v/login.txt": 404,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want && !(want == 404 && (w.Code == 301 || w.Code == 307)) {
			t.Errorf("%s: %d want %d", path, w.Code, want)
		}
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/v/assets/js/login.js", nil))
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("js content type %q", w.Header().Get("Content-Type"))
	}
}
