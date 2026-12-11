package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var pcsName = regexp.MustCompile(`PCS_[A-Z_]+`)

// Every PCS_* name the server reads must be documented in the env example, so
// an operator never has to guess a setting.
func TestEnvExampleListsEveryVariable(t *testing.T) {
	used := map[string]bool{}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range pcsName.FindAllString(string(b), -1) {
			used[m] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(used) < 10 {
		t.Fatalf("found only %d PCS_* names, the scan is broken", len(used))
	}
	example, err := os.ReadFile("../../deploy/pcserver.env.example")
	if err != nil {
		t.Fatal(err)
	}
	for name := range used {
		if !strings.Contains(string(example), name) {
			t.Errorf("%s is read by the server but missing from deploy/pcserver.env.example", name)
		}
	}
}

// The env example is read by systemd, which does not strip inline comments.
func TestEnvExampleHasNoInlineComments(t *testing.T) {
	b, err := os.ReadFile("../../deploy/pcserver.env.example")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, "=") && !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, " #") {
			t.Fatalf("inline comment would become part of the value: %q", line)
		}
	}
}

func TestUnitFileHardening(t *testing.T) {
	b, err := os.ReadFile("../../deploy/pcserver.service")
	if err != nil {
		t.Fatal(err)
	}
	unit := string(b)
	for _, want := range []string{
		"NoNewPrivileges=true",
		"ProtectSystem=strict",
		"CAP_NET_BIND_SERVICE",
		"MemoryMax=300M",
		"User=pcserver",
		"EnvironmentFile=/etc/pcserver/pcserver.env",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit file lacks %q", want)
		}
	}
}

func TestTrustProxyOnlyFromLoopback(t *testing.T) {
	var seen string
	h := trustProxy(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.RemoteAddr }))

	// Local Caddy or nginx: the last X-Forwarded-For entry is the visitor.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("X-Forwarded-For", "198.51.100.1, 198.51.100.7")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if seen != "198.51.100.7:0" {
		t.Fatalf("loopback peer: RemoteAddr %q", seen)
	}

	// Someone who reaches the port directly cannot choose their address.
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.50:4000"
	r.Header.Set("X-Forwarded-For", "192.0.2.1")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if seen != "203.0.113.50:4000" {
		t.Fatalf("remote peer: RemoteAddr %q", seen)
	}
}

func TestNextBackupAtIsDaily0310(t *testing.T) {
	loc := time.Local
	at := func(y int, m time.Month, d, h, min int) time.Time {
		return time.Date(y, m, d, h, min, 0, 0, loc)
	}
	if got := nextBackupAt(at(2026, 12, 12, 2, 0)); !got.Equal(at(2026, 12, 12, 3, 10)) {
		t.Fatalf("before 03:10: %v", got)
	}
	if got := nextBackupAt(at(2026, 12, 12, 3, 10)); !got.Equal(at(2026, 12, 13, 3, 10)) {
		t.Fatalf("exactly 03:10 must wait a day: %v", got)
	}
	if got := nextBackupAt(at(2026, 12, 31, 23, 59)); !got.Equal(at(2027, 1, 1, 3, 10)) {
		t.Fatalf("year end: %v", got)
	}
}

func TestBackupKeepFromEnv(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if n, err := backupKeep(get(nil)); err != nil || n != 7 {
		t.Fatalf("default: %d %v", n, err)
	}
	if _, err := backupKeep(get(map[string]string{"PCS_BACKUP_KEEP": "0"})); err == nil {
		t.Fatal("0 must be refused")
	}
}

func TestBackupCommandWritesCopyAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "copy.db")
	env := envFor(dir)
	stdout, stderr, done := tempStd(t)
	_ = stderr
	if code := run([]string{"backup", "--out", out}, env, stdout, stderr); code != 0 {
		t.Fatalf("first backup exit %d", code)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("copy missing: %v", err)
	}
	if code := run([]string{"backup", "--out", out}, env, stdout, stderr); code == 0 {
		t.Fatal("second backup must refuse to overwrite")
	}
	done()
}
