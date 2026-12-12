// Command pcserver is the VPS front door: passkey login, phone linking and the
// tunnel to the home PC. See docs/superpowers/specs/2026-12-12-project4-vps-passkeys-design.md.
package main

import (
	"fmt"
	"os"
)

var version = "dev"

func main() { os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr)) }

func run(args []string, getenv func(string) string, stdout, stderr *os.File) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		return serve(getenv, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, version)
		return 0
	case "pair":
		return pair(args, getenv, stdout, stderr)
	case "admin-invite":
		return adminInvite(getenv, stdout, stderr)
	case "sessions":
		return sessionsCmd(args, getenv, stdout, stderr)
	case "backup":
		return backupCmd(args, getenv, stdout, stderr)
	case "push":
		return pushCmd(args, getenv, stdout, stderr)
	case "pc":
		fmt.Fprintf(stderr, "pcserver %s: not implemented\n", cmd)
		return 2
	default:
		fmt.Fprintf(stderr, "pcserver: unknown command %q (serve, pair, admin-invite, backup, sessions, push, pc)\n", cmd)
		return 2
	}
}
