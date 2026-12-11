package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

// backupHour and backupMinute are the local time of the daily copy (03:10).
const (
	backupHour   = 3
	backupMinute = 10
)

// backupKeep reads PCS_BACKUP_KEEP (default 7 daily copies).
func backupKeep(getenv func(string) string) (int, error) {
	v := strings.TrimSpace(getenv("PCS_BACKUP_KEEP"))
	if v == "" {
		return 7, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("PCS_BACKUP_KEEP %q must be a positive number", v)
	}
	return n, nil
}

// backupDir is the folder of the daily copies: PCS_DATA_DIR/backups.
func backupDir(dataDir string) string { return filepath.Join(dataDir, "backups") }

// nextBackupAt returns the next 03:10 local time strictly after now.
func nextBackupAt(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), backupHour, backupMinute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// startDailyBackup runs a copy at 03:10 every day until the process exits.
// A failed copy is logged and the loop keeps going.
func startDailyBackup(db *store.DB, dir string, keep int, log *slog.Logger, now func() time.Time) {
	go func() {
		for {
			wait := nextBackupAt(now()).Sub(now())
			time.Sleep(wait)
			path, err := store.Backup(db, dir, keep)
			if err != nil {
				log.Error("daily backup failed", "err", err)
				continue
			}
			log.Info("daily backup written", "file", filepath.Base(path))
		}
	}()
}

// backupCmd implements: pcserver backup --out file
// It works while serve runs (SQLite WAL) and refuses to overwrite the file.
func backupCmd(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "path of the copy to write (must not exist)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *out == "" {
		fmt.Fprintln(stderr, "usage: pcserver backup --out file")
		return 2
	}
	d, closeDB, err := cliDeps(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver backup:", err)
		return 2
	}
	defer closeDB()
	if err := store.Snapshot(d.DB, *out); err != nil {
		fmt.Fprintln(stderr, "pcserver backup:", err)
		return 1
	}
	fmt.Fprintln(stdout, *out)
	return 0
}
