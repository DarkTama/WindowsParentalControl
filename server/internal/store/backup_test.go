package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupKeepsSevenAndIsReadable(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	want, err := db.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "backups")
	var last string
	for day := 1; day <= 9; day++ {
		now := time.Date(2026, time.December, day, 3, 10, 0, 0, time.Local)
		last, err = backupAt(db, dir, 7, now)
		if err != nil {
			t.Fatalf("day %d: %v", day, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 7 {
		t.Fatalf("want 7 copies, got %d", len(entries))
	}
	if filepath.Base(last) != "pcserver-20261209.db" {
		t.Fatalf("newest copy named %q", filepath.Base(last))
	}
	if _, err := os.Stat(filepath.Join(dir, "pcserver-20261201.db")); !os.IsNotExist(err) {
		t.Fatalf("oldest copy should be pruned, stat err %v", err)
	}

	copyDB, err := sql.Open("sqlite", last)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var got int
	if err := copyDB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&got); err != nil {
		t.Fatalf("read newest copy: %v", err)
	}
	if got != want {
		t.Fatalf("schema_version %d, want %d", got, want)
	}
}

func TestBackupSameDayReplacesAndPrunesOnlyOwnNames(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	keepMe := filepath.Join(dir, "by-hand.db")
	if err := os.WriteFile(keepMe, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 5, 3, 10, 0, 0, time.Local)
	for i := 0; i < 2; i++ {
		if _, err := backupAt(db, dir, 1, now); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if _, err := os.Stat(keepMe); err != nil {
		t.Fatalf("operator file removed: %v", err)
	}
}

func TestSnapshotRefusesExistingFile(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	out := filepath.Join(t.TempDir(), "out.db")
	if err := os.WriteFile(out, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Snapshot(db, out); err == nil {
		t.Fatal("want refusal for an existing file")
	}
}

func TestBackupKeepMustBePositive(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := Backup(db, t.TempDir(), 0); err == nil {
		t.Fatal("keep 0 must fail")
	}
}
