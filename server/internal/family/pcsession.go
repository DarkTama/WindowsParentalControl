package family

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/devices"
	"github.com/darktama/parentalcontrol/server/internal/ratelimit"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

const (
	pcSessionTokenTTL  = 60 * time.Second
	pcSessionCookieTTL = 12 * time.Hour

	pcSessPrefix     = "pcsess:"
	pcSessOpenPrefix = "pcsess_open:"
)

type pcSessionTokenRecord struct {
	PCID      string `json:"pcId"`
	ChildSid  string `json:"childSid"`
	ChildName string `json:"childName"`
	To        string `json:"to"`
	ExpiresAt int64  `json:"expiresAt"`
}

type pcSessionService struct {
	d         app.Deps
	redeemLim *ratelimit.Limiter
}

func registerPCSession(mux *http.ServeMux, d app.Deps) {
	ps := &pcSessionService{
		d:         d,
		redeemLim: ratelimit.New(10.0/600.0, 10),
	}
	tunnel.RegisterOp("fam.session.create", ps.rpcSessionCreate)
	mux.HandleFunc("POST /api/vps/pcsession/redeem", ps.handleRedeem)
}

func (ps *pcSessionService) rpcSessionCreate(ctx context.Context, pcID string, raw json.RawMessage) (any, error) {
	var a SessionCreateArgs
	if err := json.Unmarshal(raw, &a); err != nil || strings.TrimSpace(a.ChildSid) == "" {
		return nil, errors.New("bad_args")
	}
	to := a.To
	if to == "" {
		to = "chat"
	}
	if to != "chat" && to != "ask" {
		return nil, errors.New("bad_args")
	}

	now := nowOf(ps.d).Unix()
	exp := now + int64(pcSessionTokenTTL/time.Second)
	tok := store.Token(20)
	hash := store.Hash(tok)
	rec := pcSessionTokenRecord{
		PCID:      pcID,
		ChildSid:  a.ChildSid,
		ChildName: strings.TrimSpace(a.ChildName),
		To:        to,
		ExpiresAt: exp,
	}
	val, _ := json.Marshal(rec)
	openKey := pcSessOpenPrefix + pcID + ":" + a.ChildSid

	tx, err := ps.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var prevHash string
	if err := tx.QueryRowContext(ctx, `SELECT v FROM server_kv WHERE k=?`, openKey).Scan(&prevHash); err == nil && prevHash != "" {
		_, _ = tx.ExecContext(ctx, `DELETE FROM server_kv WHERE k=?`, pcSessPrefix+prevHash)
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO server_kv(k, v) VALUES(?, ?)`, pcSessPrefix+hash, string(val)); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO server_kv(k, v) VALUES(?, ?)`, openKey, hash); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return SessionCreateReply{
		URL:       strings.TrimRight(ps.d.Cfg.Origin, "/") + "/pc#" + tok,
		ExpiresAt: exp,
	}, nil
}

func (ps *pcSessionService) handleRedeem(w http.ResponseWriter, r *http.Request) {
	if !auth.CheckOrigin(ps.d.Cfg, r) {
		failJSON(w, http.StatusForbidden, "origin")
		return
	}
	ip := clientIP(ps.d, r)
	if ok, wait := ps.redeemLim.Allow(ip); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		failJSON(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &req) || strings.TrimSpace(req.Token) == "" {
		failJSON(w, http.StatusBadRequest, "session_invalid")
		return
	}
	if devices.Default == nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}

	hash := store.Hash(strings.TrimSpace(req.Token))
	now := nowOf(ps.d).Unix()
	ctx := r.Context()

	tx, err := ps.d.DB.BeginTx(ctx, nil)
	if err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	defer tx.Rollback()

	var rawVal string
	err = tx.QueryRowContext(ctx, `SELECT v FROM server_kv WHERE k=?`, pcSessPrefix+hash).Scan(&rawVal)
	if errors.Is(err, sql.ErrNoRows) {
		failJSON(w, http.StatusBadRequest, "session_invalid")
		return
	}
	if err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	// Single-use: remove immediately inside the transaction.
	if _, err := tx.ExecContext(ctx, `DELETE FROM server_kv WHERE k=?`, pcSessPrefix+hash); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	var rec pcSessionTokenRecord
	if json.Unmarshal([]byte(rawVal), &rec) != nil {
		_ = tx.Commit()
		failJSON(w, http.StatusBadRequest, "session_invalid")
		return
	}
	_, _ = tx.ExecContext(ctx, `DELETE FROM server_kv WHERE k=? AND v=?`, pcSessOpenPrefix+rec.PCID+":"+rec.ChildSid, hash)
	if now >= rec.ExpiresAt {
		_ = tx.Commit()
		failJSON(w, http.StatusBadRequest, "session_invalid")
		return
	}

	var personID sql.NullInt64
	_ = tx.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref=? AND disabled_at IS NULL`, RoleChild, rec.ChildSid).Scan(&personID)
	var personVal any
	if personID.Valid {
		personVal = personID.Int64
	}
	devID := store.Token(12)
	key := store.Token(32)
	exp := now + int64(pcSessionCookieTTL/time.Second)
	name := formatPCDeviceName(rec.ChildName)
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, last_seen_at, kind, expires_at, person_id)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		devID, rec.PCID, rec.ChildSid, store.Hash(key), name, devices.StatusActive, now, now, KindPC, exp, personVal); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	if err := tx.Commit(); err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}

	_, _ = ps.d.DB.Exec(`INSERT INTO audit(at, actor, action, detail) VALUES(?,?,?,?)`, now, "pcsession", "device.pc_session", devID)
	devices.Default.SetDeviceCookie(w, key, pcSessionCookieTTL)
	target := "/chat"
	if rec.To == "ask" {
		target = "/chat#/ask"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"redirect": target,
	})
}

func formatPCDeviceName(childName string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(childName) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	clean := b.String()
	if clean == "" {
		return "PC"
	}
	out := "PC · " + clean
	for utf8.RuneCountInString(out) > 40 {
		_, sz := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-sz]
	}
	return out
}

func clientIP(d app.Deps, r *http.Request) string {
	if d.Cfg.TLSMode == "proxy" {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}
