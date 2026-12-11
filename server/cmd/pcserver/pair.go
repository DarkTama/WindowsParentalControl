package main

import (
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

// pair implements `pcserver pair [--name N] [--replace]`: it prints a one-time
// pairing code for the PC app. Needs shell access to the VPS.
func pair(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pair", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "display name of the PC")
	replace := fs.Bool("replace", false, "rotate the secret of the already paired PC")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.FromEnv(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver:", err)
		return 2
	}
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver: open database:", err)
		return 1
	}
	defer db.Close()
	lim := app.DefaultLimits()
	code, err := tunnel.CreatePairCode(db, *name, *replace, lim, time.Now())
	if err != nil {
		fmt.Fprintln(stderr, "pcserver:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s\nEnter this code in the PC app within %d minutes. It works once.\n", code, int(lim.PairCode.Minutes()))
	return 0
}

