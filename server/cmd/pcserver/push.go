package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/push"
)

// startPush builds the push service (VAPID keys are created on the first
// start and kept in the database), starts its workers and plugs it into the
// chat core. The workers end with the process.
func startPush(core *chat.Core, d app.Deps) (*push.Service, error) {
	if d.DB == nil { // a bare Deps in a handler test: nothing to push with
		return nil, nil
	}
	svc, err := push.New(push.Options{DB: d.DB, Log: d.Log, Now: d.Now, Subscriber: d.Cfg.Origin})
	if err != nil {
		return nil, err
	}
	svc.Start(context.Background())
	core.EnablePush(svc)
	return svc, nil
}

// pushCmd implements: pcserver push rotate-keys
// It writes a new key pair; the running server picks it up on the next push.
// Every phone subscribes again the next time it opens the chat.
func pushCmd(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "rotate-keys" {
		fmt.Fprintln(stderr, "usage: pcserver push rotate-keys")
		return 2
	}
	d, closeDB, err := cliDeps(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver push:", err)
		return 2
	}
	defer closeDB()
	if _, err := push.RotateKeys(d.DB, time.Now()); err != nil {
		fmt.Fprintln(stderr, "pcserver push:", err)
		return 1
	}
	fmt.Fprintln(stdout, "new push keys written; phones subscribe again the next time they open the chat")
	return 0
}
