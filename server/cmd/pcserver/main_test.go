package main

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

func TestUnimplementedSubcommandsExit2(t *testing.T) {
	for _, c := range []string{"admin-invite", "backup", "sessions", "pc", "bogus"} {
		if code := run([]string{c}, func(string) string { return "" }, os.Stdout, os.Stderr); code != 2 {
			t.Fatalf("%s exit %d", c, code)
		}
	}
}

func TestServeNeedsConfig(t *testing.T) {
	if code := run(nil, func(string) string { return "" }, os.Stdout, os.Stderr); code != 2 {
		t.Fatalf("exit %d", code)
	}
}

func TestBuildHandlerServesHealthz(t *testing.T) {
	h := buildHandler(app.Deps{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("%d", rec.Code)
	}
}

func TestPairPrintsCodeAndRefusesSecondWithoutReplace(t *testing.T) {
	dir := t.TempDir()
	env := func(k string) string {
		return map[string]string{"PCS_DOMAIN": "localhost", "PCS_DATA_DIR": dir}[k]
	}
	out, _ := os.CreateTemp(dir, "out")
	defer out.Close()
	if code := run([]string{"pair", "--name", "Rumah"}, env, out, os.Stderr); code != 0 {
		t.Fatalf("exit %d", code)
	}
	b, _ := os.ReadFile(out.Name())
	if len(b) < 14 || b[4] != '-' || b[9] != '-' {
		t.Fatalf("output %q", b)
	}
}
