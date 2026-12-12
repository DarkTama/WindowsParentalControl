package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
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

func TestMigration005OnEmptyDatabase(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if v, _ := db.SchemaVersion(); v != 6 {
		t.Fatalf("schema_version %d, want 6", v)
	}
	for _, tbl := range []string{"chat_person", "chat_conv", "chat_member", "chat_msg", "chat_image", "chat_push", "chat_person_pref", "server_kv", "fam_card", "fam_snapshot", "fam_ask_dedupe"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n); err != nil || n != 0 {
			t.Fatalf("table %s: rows %d err %v", tbl, n, err)
		}
	}
	for _, col := range [][2]string{{"devices", "kind"}, {"devices", "expires_at"}, {"devices", "person_id"}, {"passkeys", "person_id"}} {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, col[0], col[1]).Scan(&n)
		if n != 1 {
			t.Fatalf("column %s.%s missing", col[0], col[1])
		}
	}
}

// openAtV4 builds a database that stopped at migration 004 and seeds it.
func openAtV4(t *testing.T, dir string, seed string) {
	t.Helper()
	sdb, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, FileName))+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer sdb.Close()
	sdb.SetMaxOpenConns(1)
	if _, err := sdb.Exec(`CREATE TABLE schema_version (version INTEGER NOT NULL, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for v, name := range []string{"001_init.sql", "002_link_approval.sql", "003_queue_device.sql", "004_link_code.sql"} {
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sdb.Exec(string(body)); err != nil {
			t.Fatal(err)
		}
		if _, err := sdb.Exec(`INSERT INTO schema_version VALUES(?, 0)`, v+1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sdb.Exec(seed); err != nil {
		t.Fatal(err)
	}
}

const seedFamily = `
INSERT INTO admin_user(id, user_handle, created_at) VALUES(1, x'01', 1);
INSERT INTO passkeys(credential_id, credential, created_at) VALUES(x'AA', x'BB', 1), (x'AC', x'BD', 2);
INSERT INTO pcs(pc_id, secret_hash, created_at) VALUES('pc1', 'h', 1);
INSERT INTO children(pc_id, sid, name) VALUES('pc1', 'S-1', 'Kakak'), ('pc1', 'S-2', 'Adik');
INSERT INTO devices(device_id, pc_id, child_sid, key_hash, created_at) VALUES('d1','pc1','S-1','k1',1), ('d2','pc1','S-2','k2',1), ('d3','pc1','S-9','k3',1);
`

func TestMigration005BackfillsAdminAndChildren(t *testing.T) {
	dir := t.TempDir()
	openAtV4(t, dir, seedFamily)
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	one := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := db.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	admin := one(`SELECT id FROM chat_person WHERE role='admin'`)
	if one(`SELECT COUNT(*) FROM chat_person WHERE role='admin'`) != 1 {
		t.Fatal("want exactly one admin person")
	}
	if one(`SELECT COUNT(*) FROM passkeys WHERE person_id=?`, admin) != 2 {
		t.Fatal("passkeys must point at the admin person")
	}
	kid1 := one(`SELECT id FROM chat_person WHERE role='child' AND ref='S-1' AND display_name='Kakak'`)
	kid2 := one(`SELECT id FROM chat_person WHERE role='child' AND ref='S-2' AND display_name='Adik'`)
	if one(`SELECT person_id FROM devices WHERE device_id='d1'`) != kid1 || one(`SELECT person_id FROM devices WHERE device_id='d2'`) != kid2 {
		t.Fatal("devices.person_id not backfilled")
	}
	if one(`SELECT COUNT(*) FROM devices WHERE device_id='d3' AND person_id IS NULL`) != 1 {
		t.Fatal("a device of an unknown child keeps a NULL person")
	}
	if one(`SELECT COUNT(*) FROM devices WHERE kind='phone'`) != 3 {
		t.Fatal("existing devices are phones")
	}
	fam := one(`SELECT id FROM chat_conv WHERE key='family' AND kind='group'`)
	if one(`SELECT COUNT(*) FROM chat_member WHERE conv_id=? AND mode='participant'`, fam) != 3 {
		t.Fatal("the family group has the admin and both children")
	}
	for _, kid := range []int64{kid1, kid2} {
		key := fmt.Sprintf("direct:%d:%d", min(admin, kid), max(admin, kid))
		conv := one(`SELECT id FROM chat_conv WHERE key=? AND kind='direct'`, key)
		if one(`SELECT COUNT(*) FROM chat_member WHERE conv_id=? AND person_id IN (?,?)`, conv, admin, kid) != 2 ||
			one(`SELECT COUNT(*) FROM chat_member WHERE conv_id=?`, conv) != 2 {
			t.Fatalf("direct chat %s has the wrong members", key)
		}
	}
	if one(`SELECT COUNT(*) FROM chat_conv`) != 3 {
		t.Fatal("want the group and two direct chats")
	}
}

func TestMigration005Twice(t *testing.T) {
	dir := t.TempDir()
	openAtV4(t, dir, seedFamily)
	count := func(db *DB) [3]int {
		var c [3]int
		db.QueryRow(`SELECT COUNT(*) FROM chat_person`).Scan(&c[0])
		db.QueryRow(`SELECT COUNT(*) FROM chat_conv`).Scan(&c[1])
		db.QueryRow(`SELECT COUNT(*) FROM chat_member`).Scan(&c[2])
		return c
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first := count(db)
	db.Close()
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := count(db); got != first || first != [3]int{3, 3, 7} {
		t.Fatalf("first %v, second %v", first, got)
	}
	var rows int
	db.QueryRow(`SELECT COUNT(*) FROM schema_version WHERE version=5`).Scan(&rows)
	if rows != 1 {
		t.Fatalf("version 5 recorded %d times", rows)
	}
}
