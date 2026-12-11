package main

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

func TestUnimplementedSubcommandsExit2(t *testing.T) {
	for _, c := range []string{"pair", "admin-invite", "backup", "sessions", "pc", "bogus"} {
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
