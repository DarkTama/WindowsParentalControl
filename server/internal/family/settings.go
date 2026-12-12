package family

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

// fam.settings.set (PC → VPS) carries the two admin settings the VPS needs:
// whether chat is on for the family, and the day-off template. Both live in
// server_kv. Both fields are optional so a later field is only an addition.
type settingsArgs struct {
	ChatEnabled    *bool           `json:"chatEnabled"`
	DayoffTemplate *dayOffTemplate `json:"dayoffTemplate"`
}

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

const kvChatEnabled = "chat_enabled"

// ChatEnabled reports the admin's chat switch. Off until the PC says otherwise.
func ChatEnabled(db *store.DB) bool {
	if db == nil {
		return false
	}
	var v string
	if err := db.QueryRow(`SELECT v FROM server_kv WHERE k=?`, kvChatEnabled).Scan(&v); err != nil {
		return false
	}
	return v == "1"
}

func (f *familyService) handleSettingsOp(ctx context.Context, _ string, raw json.RawMessage) (any, error) {
	var a settingsArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, errors.New("bad_args")
	}
	var tmpl []byte
	if a.DayoffTemplate != nil {
		t := a.DayoffTemplate
		if t.Minutes < 1 || t.Minutes > 480 || !hhmm.MatchString(t.Start) || !hhmm.MatchString(t.End) || t.End <= t.Start {
			return nil, errors.New("bad_args")
		}
		tmpl, _ = json.Marshal(t)
	}
	const upsert = `INSERT INTO server_kv(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`
	tx, err := f.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, errors.New("server")
	}
	defer tx.Rollback()
	if a.ChatEnabled != nil {
		v := "0"
		if *a.ChatEnabled {
			v = "1"
		}
		if _, err := tx.ExecContext(ctx, upsert, kvChatEnabled, v); err != nil {
			return nil, errors.New("server")
		}
	}
	if tmpl != nil {
		if _, err := tx.ExecContext(ctx, upsert, "dayoff_template", string(tmpl)); err != nil {
			return nil, errors.New("server")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("server")
	}
	return map[string]bool{"ok": true}, nil
}
