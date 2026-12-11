package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandlerHealthzAndHeaders(t *testing.T) {
	h := Handler(Deps{}, http.NewServeMux())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	for _, k := range []string{"Strict-Transport-Security", "Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "X-Frame-Options"} {
		if rec.Header().Get(k) == "" {
			t.Fatalf("missing %s", k)
		}
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/nope", nil))
	if rec.Code != 404 || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("404 path: %d", rec.Code)
	}
}

func TestDefaultLimits(t *testing.T) {
	l := DefaultLimits()
	if l.LinkToken.Minutes() != 2 || l.DevicesPerChild != 5 || l.QueuePerPC != 20 || l.MaxBodyBytes != 4<<20 {
		t.Fatalf("%+v", l)
	}
}
