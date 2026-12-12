package family

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

// fam.settings.set (PC → VPS) carries the admin settings the VPS needs: whether
// chat is on for the family, the day-off template, the page language and the
// admin's display name. All of them live in server_kv. Both fields are optional so a later field is only an addition.
type settingsArgs struct {
	ChatEnabled    *bool           `json:"chatEnabled,omitempty"`
	DayoffTemplate *dayOffTemplate `json:"dayoffTemplate,omitempty"`
	Language       *string         `json:"language,omitempty"`
	AdminName      *string         `json:"adminName,omitempty"`
}

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

const kvChatEnabled = "chat_enabled"
const kvLanguage = "language"
const kvAdminName = "admin_name"

// defaultAdminName is shown until the PC has told the VPS the admin's name.
const defaultAdminName = "Admin"

// AdminName is the admin's display name as the PC last sent it.
func AdminName(db *store.DB) string {
	if db == nil {
		return defaultAdminName
	}
	var v string
	if err := db.QueryRow(`SELECT v FROM server_kv WHERE k=?`, kvAdminName).Scan(&v); err != nil || strings.TrimSpace(v) == "" {
		return defaultAdminName
	}
	return v
}

// cleanAdminName trims the name and checks it: 1 to 40 characters, no control characters.
func cleanAdminName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < 1 || n > 40 {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// LoadLanguage puts the stored admin language into app.DefaultLang (at start).
func LoadLanguage(db *store.DB) {
	if db == nil {
		return
	}
	var v string
	if err := db.QueryRow(`SELECT v FROM server_kv WHERE k=?`, kvLanguage).Scan(&v); err == nil {
		app.SetDefaultLang(v)
	}
}

// ChatEnabled reports the admin's chat switch. On unless the PC has switched it
// off: an install that never touched the setting has chat.
func ChatEnabled(db *store.DB) bool {
	if db == nil {
		return false
	}
	var v string
	if err := db.QueryRow(`SELECT v FROM server_kv WHERE k=?`, kvChatEnabled).Scan(&v); err != nil {
		return true
	}
	return v != "0"
}

// onChatOff runs after the PC switched chat off (Register sets it).
var onChatOff func()

func (f *familyService) handleSettingsOp(ctx context.Context, _ string, raw json.RawMessage) (any, error) {
	var a settingsArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, errors.New("bad_args")
	}
	var tmpl []byte
	if a.DayoffTemplate != nil {
		t := a.DayoffTemplate
		if !validDayoff(t) {
			return nil, errors.New("bad_args")
		}
		tmpl, _ = json.Marshal(t)
	}
	if a.Language != nil && *a.Language != "id" && *a.Language != "en" {
		return nil, errors.New("bad_args")
	}
	adminName := ""
	if a.AdminName != nil {
		n, ok := cleanAdminName(*a.AdminName)
		if !ok {
			return nil, errors.New("bad_args")
		}
		adminName = n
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
	if a.Language != nil {
		if _, err := tx.ExecContext(ctx, upsert, kvLanguage, *a.Language); err != nil {
			return nil, errors.New("server")
		}
	}
	if a.AdminName != nil {
		if _, err := tx.ExecContext(ctx, upsert, kvAdminName, adminName); err != nil {
			return nil, errors.New("server")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("server")
	}
	if a.AdminName != nil {
		// Open chats get a person frame, so the new name shows at once.
		if id := f.adminPersonID(ctx); id > 0 {
			_ = f.core.RenamePerson(ctx, id, adminName)
		}
	}
	if a.Language != nil {
		app.SetDefaultLang(*a.Language)
	}
	if a.ChatEnabled != nil && !*a.ChatEnabled && onChatOff != nil {
		onChatOff()
	}
	return map[string]bool{"ok": true}, nil
}

// settingsView is what the admin page shows and what the PC accepts.
type settingsView struct {
	ChatEnabled    bool           `json:"chatEnabled"`
	DayoffTemplate dayOffTemplate `json:"dayoffTemplate"`
	AdminName      string         `json:"adminName"`
}

func (f *familyService) currentSettings(ctx context.Context) settingsView {
	return settingsView{ChatEnabled: ChatEnabled(f.d.DB), DayoffTemplate: f.dayOffTemplate(ctx), AdminName: AdminName(f.d.DB)}
}

func (f *familyService) adminOnly(w http.ResponseWriter, r *http.Request) bool {
	p, ok := f.core.Who(w, r)
	if !ok {
		return false
	}
	if p.Role != RoleAdmin {
		writeFamErr(w, http.StatusForbidden, "forbidden")
		return false
	}
	return true
}

// GET /api/fam/settings (admin): the values as the VPS last heard them from the PC.
func (f *familyService) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if !f.adminOnly(w, r) {
		return
	}
	writeFamJSON(w, http.StatusOK, f.currentSettings(r.Context()))
}

// POST /api/fam/settings (admin): chatEnabled, dayoffTemplate and/or adminName. The PC owns both, so the
// change goes to the PC's own settings API first and is kept here only once the PC took it.
// With the tunnel down it answers pc_offline and changes nothing.
func (f *familyService) handleSetSettings(w http.ResponseWriter, r *http.Request) {
	if !f.adminOnly(w, r) {
		return
	}
	var a settingsArgs
	if !decodeSmallJSON(w, r, &a) {
		return
	}
	if a.ChatEnabled == nil && a.DayoffTemplate == nil && a.AdminName == nil {
		writeFamErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if t := a.DayoffTemplate; t != nil && !validDayoff(t) {
		writeFamErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if a.AdminName != nil {
		if _, ok := cleanAdminName(*a.AdminName); !ok {
			writeFamErr(w, http.StatusBadRequest, "bad_request")
			return
		}
	}
	if !f.pcOnline() {
		writeFamErr(w, http.StatusServiceUnavailable, "pc_offline")
		return
	}
	body, _ := json.Marshal(a)
	res, err := f.d.Tunnel.Forward(r.Context(), app.Req{
		Method:   http.MethodPost,
		Path:     "/api/admin/settings",
		Headers:  map[string]string{"content-type": "application/json"},
		Body:     body,
		Identity: app.Identity{Role: RoleAdmin},
	})
	if err != nil {
		writeTunnelForwardErr(w, err)
		return
	}
	if res.Status >= 400 {
		writeForwardError(w, res)
		return
	}
	// The PC also sends fam.settings.set after it saved; doing the same write here is idempotent
	// and lets the page show the new values at once.
	if _, err := f.handleSettingsOp(r.Context(), "", body); err != nil {
		writeFamErr(w, http.StatusInternalServerError, "server")
		return
	}
	writeFamJSON(w, http.StatusOK, f.currentSettings(r.Context()))
}

func validDayoff(t *dayOffTemplate) bool {
	return t.Minutes >= 1 && t.Minutes <= 480 && hhmm.MatchString(t.Start) && hhmm.MatchString(t.End) && t.End > t.Start
}
