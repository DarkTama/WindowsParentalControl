package family

import (
	"context"
	"strings"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
)

const askDedupeTTL = 48 * time.Hour

func registerRetention(d app.Deps, core *chat.Core) {
	env := core.Env()
	env.OnPurge = append(env.OnPurge, func(msgIDs []int64) {
		if len(msgIDs) == 0 {
			return
		}
		placeholders := strings.Repeat("?,", len(msgIDs))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(msgIDs))
		for i, id := range msgIDs {
			args[i] = id
		}
		if _, err := d.DB.Exec(`DELETE FROM fam_card WHERE msg_id IN (`+placeholders+`) AND state IN ('approved','partial','declined','cancelled','expired','dropped')`, args...); err != nil && d.Log != nil {
			d.Log.Warn("family: purge cards failed", "err", err)
		}
	})
	env.OnSweep = append(env.OnSweep, func(ctx context.Context, now time.Time) {
		cutoff := now.Add(-askDedupeTTL).Unix()
		if _, err := d.DB.ExecContext(ctx, `DELETE FROM fam_ask_dedupe WHERE created_at < ?`, cutoff); err != nil && d.Log != nil {
			d.Log.Warn("family: purge ask dedupe failed", "err", err)
		}
	})
}
