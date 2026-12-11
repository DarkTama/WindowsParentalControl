package store

import (
	"strings"
	"testing"
)

func TestOpenMigratesTwiceAndHashesStable(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	v1, err := db.SchemaVersion()
	if err != nil || v1 < 1 {
		t.Fatalf("version %d err %v", v1, err)
	}
	for _, tbl := range []string{"admin_user", "passkeys", "admin_sessions", "enroll_tokens", "pcs", "pair_codes", "children", "link_tokens", "devices", "queue", "audit"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&n); err != nil || n != 1 {
			t.Fatalf("table %s missing (%v)", tbl, err)
		}
	}
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode %q %v", mode, err)
	}
	db.Close()

	db2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	v2, _ := db2.SchemaVersion()
	var rows int
	db2.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&rows)
	if v2 != v1 || rows != v1 {
		t.Fatalf("version changed or duplicated: %d -> %d, rows %d", v1, v2, rows)
	}

	if got := Hash("a"); !strings.HasPrefix(got, "ca978112") || len(got) != 64 || got != Hash("a") {
		t.Fatalf("hash %q", got)
	}
	a, b := Token(32), Token(32)
	if len(a) != 43 || a == b {
		t.Fatalf("token %q %q", a, b)
	}
}
