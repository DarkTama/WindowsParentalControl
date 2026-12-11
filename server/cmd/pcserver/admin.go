package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

// cliDeps opens the database for a one-shot subcommand (it works while serve runs: SQLite WAL).
func cliDeps(getenv func(string) string) (app.Deps, func(), error) {
	cfg, err := config.FromEnv(getenv)
	if err != nil {
		return app.Deps{}, nil, err
	}
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return app.Deps{}, nil, err
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return app.Deps{Cfg: cfg, DB: db, Log: log, Limits: app.DefaultLimits(), Now: time.Now}, func() { db.Close() }, nil
}

// adminInvite prints a 10-minute, single-use link for adding a passkey. Needs shell access to the VPS.
func adminInvite(getenv func(string) string, stdout, stderr *os.File) int {
	d, closeDB, err := cliDeps(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver admin-invite:", err)
		return 2
	}
	defer closeDB()
	tok, err := auth.NewEnrolToken(d, "admin-invite")
	if err != nil {
		fmt.Fprintln(stderr, "pcserver admin-invite:", err)
		return 1
	}
	fmt.Fprintln(stdout, auth.EnrolURL(d.Cfg.Origin, tok))
	fmt.Fprintf(stderr, "Valid for %d minutes, single use. Open it on the phone or device that will hold the passkey.\n", int(d.Limits.EnrollToken.Minutes()))
	return 0
}

// sessionsCmd implements: pcserver sessions revoke --all
func sessionsCmd(args []string, getenv func(string) string, stdout, stderr *os.File) int {
	if len(args) == 0 || args[0] != "revoke" {
		fmt.Fprintln(stderr, "usage: pcserver sessions revoke --all")
		return 2
	}
	fs := flag.NewFlagSet("sessions revoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	all := fs.Bool("all", false, "sign every admin out")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if !*all {
		fmt.Fprintln(stderr, "usage: pcserver sessions revoke --all")
		return 2
	}
	d, closeDB, err := cliDeps(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver sessions:", err)
		return 2
	}
	defer closeDB()
	n, err := auth.RevokeAllSessions(context.Background(), d)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver sessions:", err)
		return 1
	}
	fmt.Fprintf(stdout, "revoked %d admin session(s)\n", n)
	return 0
}
