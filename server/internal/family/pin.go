package family

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

// UnlockCookie is the child's per-device PIN unlock cookie.
const UnlockCookie = "__Host-pc_unlock"

const (
	pinMaxFails     = 5
	pinLockDuration = 15 * time.Minute
	pinUnlockIdle   = 30 * time.Minute

	pinUnlockPrefix = "pin_unlock:"

	argonTime    = 1
	argonMemory  = 16 * 1024
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16
)

type pinUnlockRecord struct {
	PersonID     int64  `json:"personId"`
	CredentialID string `json:"credentialId"`
	SetAt        int64  `json:"setAt"`
	LastActiveAt int64  `json:"lastActiveAt"`
	ExpiresAt    int64  `json:"expiresAt"`
}

type pinService struct {
	d    app.Deps
	core *chat.Core
}

func registerPIN(mux *http.ServeMux, d app.Deps, core *chat.Core) {
	ps := &pinService{d: d, core: core}
	core.Env().OnCredentialGone = append(core.Env().OnCredentialGone, ps.onCredentialGone)
	mux.HandleFunc("POST /api/chat/pin/set", ps.handleSet)
	mux.HandleFunc("POST /api/chat/pin/clear", ps.handleClear)
	mux.HandleFunc("POST /api/chat/pin/reset-lock", ps.handleResetLock)
	mux.HandleFunc("POST /api/chat/pin/unlock", ps.handleUnlock)
	mux.HandleFunc("GET /api/chat/pin/status", ps.handleStatus)
}

func validPinDigits(pin string) bool {
	if len(pin) < 4 || len(pin) > 6 {
		return false
	}
	for i := 0; i < len(pin); i++ {
		if pin[i] < '0' || pin[i] > '9' {
			return false
		}
	}
	return true
}

func hashPin(pin string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pin), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyPin(encoded, pin string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m == 0 || t == 0 || p == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(pin), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// checkPinRequired reports whether the child person has a PIN set that is not
// currently unlocked by a valid, non-idle __Host-pc_unlock cookie.
func checkPinRequired(d app.Deps, r *http.Request, personID int64, credentialID string) bool {
	if d.DB == nil || personID <= 0 {
		return false
	}
	var pinHash sql.NullString
	var pinSetAt sql.NullInt64
	err := d.DB.QueryRowContext(r.Context(), `SELECT pin_hash, pin_set_at FROM chat_person_pref WHERE person_id=?`, personID).
		Scan(&pinHash, &pinSetAt)
	if errors.Is(err, sql.ErrNoRows) || !pinHash.Valid || pinHash.String == "" {
		return false
	}
	if err != nil {
		return true
	}
	c, err := r.Cookie(UnlockCookie)
	if err != nil || c.Value == "" {
		return true
	}
	k := pinUnlockPrefix + store.Hash(c.Value)
	var raw string
	if err := d.DB.QueryRowContext(r.Context(), `SELECT v FROM server_kv WHERE k=?`, k).Scan(&raw); err != nil {
		return true
	}
	var rec pinUnlockRecord
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return true
	}
	now := nowOf(d).Unix()
	if rec.PersonID != personID || rec.CredentialID != credentialID || rec.SetAt != pinSetAt.Int64 || now >= rec.ExpiresAt {
		if now >= rec.ExpiresAt {
			_, _ = d.DB.Exec(`DELETE FROM server_kv WHERE k=?`, k)
		}
		return true
	}
	if now > rec.LastActiveAt {
		rec.LastActiveAt = now
		rec.ExpiresAt = now + int64(pinUnlockIdle/time.Second)
		if b, err := json.Marshal(rec); err == nil {
			_, _ = d.DB.ExecContext(r.Context(), `UPDATE server_kv SET v=? WHERE k=?`, string(b), k)
		}
	}
	return false
}

func (ps *pinService) deleteUnlocksForPerson(ctx context.Context, personID int64) {
	ps.deleteUnlocksWhere(ctx, func(rec pinUnlockRecord) bool { return rec.PersonID == personID })
}

func (ps *pinService) onCredentialGone(credentialID string) {
	if credentialID == "" || ps.d.DB == nil {
		return
	}
	ps.deleteUnlocksWhere(context.Background(), func(rec pinUnlockRecord) bool { return rec.CredentialID == credentialID })
}

func (ps *pinService) deleteUnlocksWhere(ctx context.Context, match func(pinUnlockRecord) bool) {
	rows, err := ps.d.DB.QueryContext(ctx, `SELECT k, v FROM server_kv WHERE k LIKE ?`, pinUnlockPrefix+"%")
	if err != nil {
		return
	}
	var keys []string
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			var rec pinUnlockRecord
			if json.Unmarshal([]byte(v), &rec) == nil && match(rec) {
				keys = append(keys, k)
			}
		}
	}
	rows.Close()
	for _, k := range keys {
		_, _ = ps.d.DB.ExecContext(ctx, `DELETE FROM server_kv WHERE k=?`, k)
	}
}

func (ps *pinService) requireChildTarget(ctx context.Context, personID int64) bool {
	if personID <= 0 {
		return false
	}
	var role string
	err := ps.d.DB.QueryRowContext(ctx, `SELECT role FROM chat_person WHERE id=? AND disabled_at IS NULL`, personID).Scan(&role)
	return err == nil && role == RoleChild
}

func (ps *pinService) handleSet(w http.ResponseWriter, r *http.Request) {
	p, ok := ps.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleAdmin {
		failJSON(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		PersonID int64  `json:"personId"`
		Pin      string `json:"pin"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validPinDigits(req.Pin) {
		failJSON(w, http.StatusBadRequest, "bad_pin")
		return
	}
	if !ps.requireChildTarget(r.Context(), req.PersonID) {
		failJSON(w, http.StatusNotFound, "not_found")
		return
	}
	hash, err := hashPin(req.Pin)
	if err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	now := nowOf(ps.d).Unix()
	if _, err := ps.d.DB.ExecContext(r.Context(), `INSERT INTO chat_person_pref(person_id, pin_hash, pin_set_at, pin_fails, pin_locked_until)
		VALUES(?,?,?,0,NULL)
		ON CONFLICT(person_id) DO UPDATE SET pin_hash=excluded.pin_hash, pin_set_at=excluded.pin_set_at, pin_fails=0, pin_locked_until=NULL`,
		req.PersonID, hash, now); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	ps.deleteUnlocksForPerson(r.Context(), req.PersonID)
	_, _ = ps.d.DB.Exec(`INSERT INTO audit(at, actor, action, detail) VALUES(?,?,?,?)`, now, "admin", "pin.set", strconv.FormatInt(req.PersonID, 10))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (ps *pinService) handleClear(w http.ResponseWriter, r *http.Request) {
	p, ok := ps.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleAdmin {
		failJSON(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		PersonID int64 `json:"personId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !ps.requireChildTarget(r.Context(), req.PersonID) {
		failJSON(w, http.StatusNotFound, "not_found")
		return
	}
	if _, err := ps.d.DB.ExecContext(r.Context(), `UPDATE chat_person_pref SET pin_hash=NULL, pin_set_at=NULL, pin_fails=0, pin_locked_until=NULL WHERE person_id=?`,
		req.PersonID); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	ps.deleteUnlocksForPerson(r.Context(), req.PersonID)
	now := nowOf(ps.d).Unix()
	_, _ = ps.d.DB.Exec(`INSERT INTO audit(at, actor, action, detail) VALUES(?,?,?,?)`, now, "admin", "pin.clear", strconv.FormatInt(req.PersonID, 10))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (ps *pinService) handleResetLock(w http.ResponseWriter, r *http.Request) {
	p, ok := ps.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleAdmin {
		failJSON(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		PersonID int64 `json:"personId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !ps.requireChildTarget(r.Context(), req.PersonID) {
		failJSON(w, http.StatusNotFound, "not_found")
		return
	}
	if _, err := ps.d.DB.ExecContext(r.Context(), `UPDATE chat_person_pref SET pin_fails=0, pin_locked_until=NULL WHERE person_id=?`,
		req.PersonID); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	now := nowOf(ps.d).Unix()
	_, _ = ps.d.DB.Exec(`INSERT INTO audit(at, actor, action, detail) VALUES(?,?,?,?)`, now, "admin", "pin.reset_lock", strconv.FormatInt(req.PersonID, 10))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (ps *pinService) handleUnlock(w http.ResponseWriter, r *http.Request) {
	if !auth.CheckOrigin(ps.d.Cfg, r) {
		failJSON(w, http.StatusForbidden, "origin")
		return
	}
	p, ok := ps.core.Env().Authenticate(r)
	if !ok || p.PersonID <= 0 {
		failJSON(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if p.Role != RoleChild {
		failJSON(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		Pin string `json:"pin"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	now := nowOf(ps.d).Unix()

	var pinHash sql.NullString
	var pinSetAt, lockedUntil sql.NullInt64
	var fails int
	err := ps.d.DB.QueryRowContext(ctx, `SELECT pin_hash, pin_set_at, pin_fails, pin_locked_until FROM chat_person_pref WHERE person_id=?`, p.PersonID).
		Scan(&pinHash, &pinSetAt, &fails, &lockedUntil)
	if errors.Is(err, sql.ErrNoRows) || !pinHash.Valid || pinHash.String == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	if lockedUntil.Valid {
		if now < lockedUntil.Int64 {
			w.Header().Set("Retry-After", strconv.FormatInt(lockedUntil.Int64-now, 10))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"code":        "pin_locked",
				"lockedUntil": lockedUntil.Int64,
			})
			return
		}
		// Previous lock window ended.
		fails = 0
		_, _ = ps.d.DB.ExecContext(ctx, `UPDATE chat_person_pref SET pin_fails=0, pin_locked_until=NULL WHERE person_id=?`, p.PersonID)
	}

	if !validPinDigits(req.Pin) || !verifyPin(pinHash.String, req.Pin) {
		fails++
		if fails >= pinMaxFails {
			until := now + int64(pinLockDuration/time.Second)
			_, _ = ps.d.DB.ExecContext(ctx, `UPDATE chat_person_pref SET pin_fails=?, pin_locked_until=? WHERE person_id=?`, fails, until, p.PersonID)
			_, _ = ps.d.DB.Exec(`INSERT INTO audit(at, actor, action, detail) VALUES(?,?,?,?)`, now, "child", "pin.locked", strconv.FormatInt(p.PersonID, 10))
			w.Header().Set("Retry-After", strconv.Itoa(int(pinLockDuration/time.Second)))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"code":        "pin_locked",
				"lockedUntil": until,
			})
			return
		}
		_, _ = ps.d.DB.ExecContext(ctx, `UPDATE chat_person_pref SET pin_fails=? WHERE person_id=?`, fails, p.PersonID)
		writeJSON(w, http.StatusForbidden, map[string]any{
			"code":         "wrong_pin",
			"attemptsLeft": pinMaxFails - fails,
		})
		return
	}

	if _, err := ps.d.DB.ExecContext(ctx, `UPDATE chat_person_pref SET pin_fails=0, pin_locked_until=NULL WHERE person_id=?`, p.PersonID); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	tok := store.Token(24)
	exp := now + int64(pinUnlockIdle/time.Second)
	rec := pinUnlockRecord{
		PersonID:     p.PersonID,
		CredentialID: p.CredentialID,
		SetAt:        pinSetAt.Int64,
		LastActiveAt: now,
		ExpiresAt:    exp,
	}
	val, _ := json.Marshal(rec)
	if _, err := ps.d.DB.ExecContext(ctx, `INSERT OR REPLACE INTO server_kv(k, v) VALUES(?, ?)`, pinUnlockPrefix+store.Hash(tok), string(val)); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: UnlockCookie, Value: tok, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(pinUnlockIdle / time.Second),
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (ps *pinService) handleStatus(w http.ResponseWriter, r *http.Request) {
	p, ok := ps.core.Env().Authenticate(r)
	if !ok || p.PersonID <= 0 {
		failJSON(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx := r.Context()
	now := nowOf(ps.d).Unix()
	if p.Role == RoleAdmin {
		rows, err := ps.d.DB.QueryContext(ctx, `SELECT cp.id, COALESCE(cp.ref,''), cp.display_name, pref.pin_hash IS NOT NULL AND pref.pin_hash!='', COALESCE(pref.pin_locked_until,0)
			FROM chat_person cp LEFT JOIN chat_person_pref pref ON pref.person_id=cp.id
			WHERE cp.role=? AND cp.disabled_at IS NULL ORDER BY cp.id`, RoleChild)
		if err != nil {
			failJSON(w, http.StatusInternalServerError, "server")
			return
		}
		defer rows.Close()
		type item struct {
			PersonID    int64  `json:"personId"`
			ChildSid    string `json:"childSid"`
			Name        string `json:"name"`
			HasPin      bool   `json:"hasPin"`
			LockedUntil int64  `json:"lockedUntil,omitempty"`
		}
		out := []item{}
		for rows.Next() {
			var it item
			var lu int64
			if rows.Scan(&it.PersonID, &it.ChildSid, &it.Name, &it.HasPin, &lu) == nil {
				if lu > now {
					it.LockedUntil = lu
				}
				out = append(out, it)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"children": out})
		return
	}

	var hasPin bool
	var lu int64
	_ = ps.d.DB.QueryRowContext(ctx, `SELECT pin_hash IS NOT NULL AND pin_hash!='', COALESCE(pin_locked_until,0) FROM chat_person_pref WHERE person_id=?`,
		p.PersonID).Scan(&hasPin, &lu)
	var lockedUntil int64
	if lu > now {
		lockedUntil = lu
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hasPin":      hasPin,
		"unlocked":    !p.NeedsPin,
		"lockedUntil": lockedUntil,
	})
}
