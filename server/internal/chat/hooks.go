package chat

import (
	"context"
	"time"
)

// The hooks are slices on Env so an adapter can append before or after
// Register. They run synchronously, in order, after the change is committed;
// a hook must not block.

// FireMessage calls every OnMessage hook.
func (c *Core) FireMessage(m Message) {
	for _, h := range c.env.OnMessage {
		h(m)
	}
}

// FirePurge calls every OnPurge hook with the ids of deleted messages.
func (c *Core) FirePurge(msgIDs []int64) {
	if len(msgIDs) == 0 {
		return
	}
	for _, h := range c.env.OnPurge {
		h(msgIDs)
	}
}

// FireSweep calls every OnSweep hook during retention for time-based cleanup.
func (c *Core) FireSweep(ctx context.Context, now time.Time) {
	for _, h := range c.env.OnSweep {
		h(ctx, now)
	}
}

// FireRead calls every OnRead hook.
func (c *Core) FireRead(personID, convID, upTo int64) {
	for _, h := range c.env.OnRead {
		h(personID, convID, upTo)
	}
}
