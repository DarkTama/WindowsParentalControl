package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tempStd(t *testing.T) (*os.File, *os.File, func() (string, string)) {
	dir := t.TempDir()
	out, _ := os.Create(filepath.Join(dir, "out"))
	errf, _ := os.Create(filepath.Join(dir, "err"))
	t.Cleanup(func() { out.Close(); errf.Close() })
	return out, errf, func() (string, string) {
		o, _ := os.ReadFile(out.Name())
		e, _ := os.ReadFile(errf.Name())
		return string(o), string(e)
	}
}

func envFor(dir string) func(string) string {
	m := map[string]string{"PCS_DOMAIN": "pc.example.com", "PCS_DATA_DIR": dir, "PCS_TLS_MODE": "dev"}
	return func(k string) string { return m[k] }
}

func TestAdminInvitePrintsEnrolURLAndSessionsRevoke(t *testing.T) {
	dir := t.TempDir()
	out, errf, read := tempStd(t)
	if code := run([]string{"admin-invite"}, envFor(dir), out, errf); code != 0 {
		t.Fatalf("exit %d", code)
	}
	o, _ := read()
	o = strings.TrimSpace(o)
	if !strings.HasPrefix(o, "https://pc.example.com/enroll#") || len(o) < len("https://pc.example.com/enroll#")+20 {
		t.Fatalf("output %q", o)
	}

	out2, err2, read2 := tempStd(t)
	if code := run([]string{"sessions", "revoke"}, envFor(dir), out2, err2); code != 2 {
		t.Fatalf("revoke without --all: %d", code)
	}
	if code := run([]string{"sessions", "revoke", "--all"}, envFor(dir), out2, err2); code != 0 {
		t.Fatalf("revoke --all: %d", code)
	}
	if o2, _ := read2(); !strings.Contains(o2, "revoked 0") {
		t.Fatalf("output %q", o2)
	}
}
