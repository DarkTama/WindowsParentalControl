package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// backupName matches the daily copies written by Backup. Only these files are
// ever pruned, so a copy an operator placed in the folder by hand survives.
var backupName = regexp.MustCompile(`^pcserver-\d{8}\.db$`)

// Snapshot writes a consistent copy of db to path with VACUUM INTO. path must
// not exist yet: VACUUM INTO refuses to overwrite.
func Snapshot(db *DB, path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("backup: %s already exists", path)
	}
	if _, err := db.Exec(`VACUUM INTO ?`, path); err != nil {
		os.Remove(path)
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

// Backup writes today's copy to dir as pcserver-YYYYMMDD.db and keeps only the
// newest keep daily copies. It returns the path it wrote.
func Backup(db *DB, dir string, keep int) (string, error) {
	return backupAt(db, dir, keep, time.Now())
}

func backupAt(db *DB, dir string, keep int, now time.Time) (string, error) {
	if keep < 1 {
		return "", errors.New("backup: keep must be at least 1")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("backup dir: %w", err)
	}
	path := filepath.Join(dir, "pcserver-"+now.Format("20060102")+".db")
	// Same-day rerun: replace today's copy instead of failing on it.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := Snapshot(db, path); err != nil {
		return "", err
	}
	if err := prune(dir, keep); err != nil {
		return path, err
	}
	return path, nil
}

// prune deletes the oldest daily copies so that at most keep remain. The
// names sort by date, so the lexical order is the age order.
func prune(dir string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && backupName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}
