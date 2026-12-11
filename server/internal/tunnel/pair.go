package tunnel

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/store"
)


// newPairCode makes XXXX-XXXX-XXXX (60 bits). The alphabet has 32 symbols
// and no 0/1/I/O.
func newPairCode() string {
	const alpha = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	var b [12]byte
	rand.Read(b[:])
	out := make([]byte, 0, 14)
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, alpha[c&31])
	}
	return string(out)
}

func normalizeCode(s string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(s)))
}

// CreatePairCode stores a fresh code (killing any earlier unused ones) and
// returns it in clear once. With replace the code rotates the secret of the
// existing active PC; without it, an existing active PC is an error.
func CreatePairCode(db *store.DB, name string, replace bool, lim app.Limits, now time.Time) (string, error) {
	var active string
	err := db.QueryRow(`SELECT pc_id FROM pcs WHERE revoked_at IS NULL ORDER BY created_at DESC LIMIT 1`).Scan(&active)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var replacePC any
	switch {
	case replace && active == "":
		return "", errors.New("no paired PC to replace; run pair without --replace")
	case replace:
		replacePC = active
	case active != "":
		return "", errors.New("a PC is already paired; use --replace to rotate its secret")
	}
	if len(name) > 100 {
		name = name[:100]
	}
	code := newPairCode()
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM pair_codes WHERE used_at IS NULL`); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO pair_codes(code_hash, name, replace_pc, created_at, expires_at) VALUES(?,?,?,?,?)`,
		store.Hash(normalizeCode(code)), name, replacePC, now.Unix(), now.Add(lim.PairCode).Unix()); err != nil {
		return "", err
	}
	return code, tx.Commit()
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if ok, _ := s.limit.Allow("p:" + clientIP(r)); !ok {
		jsonErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var in struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		jsonErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	pcID, secret, ok := s.redeem(normalizeCode(in.Code), strings.TrimSpace(in.Name))
	if !ok {
		jsonErr(w, http.StatusForbidden, "pair_failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]string{"pc_id": pcID, "pc_secret": secret})
}

// redeem checks the code and, on success, creates (or rotates) the PC. A wrong
// code counts against every open code, so five wrong guesses kill them all.
func (s *Server) redeem(code, name string) (pcID, secret string, ok bool) {
	now := s.d.Now().Unix()
	tx, err := s.d.DB.Begin()
	if err != nil {
		return "", "", false
	}
	defer tx.Rollback()

	var storedName string
	var replace sql.NullString
	hit := false
	if len(code) == 12 {
		res, err := tx.Exec(`UPDATE pair_codes SET used_at = ? WHERE code_hash = ? AND used_at IS NULL AND expires_at > ? AND failures < ?`,
			now, store.Hash(code), now, s.d.Limits.PairCodeTries)
		if n, _ := resultRows(res, err); n == 1 {
			hit = true
			if tx.QueryRow(`SELECT name, replace_pc FROM pair_codes WHERE code_hash = ?`, store.Hash(code)).Scan(&storedName, &replace) != nil {
				return "", "", false
			}
		}
	}
	if !hit {
		tx.Exec(`UPDATE pair_codes SET failures = failures + 1 WHERE used_at IS NULL AND expires_at > ?`, now)
		tx.Commit()
		return "", "", false
	}
	if name == "" {
		name = storedName
	}
	if len(name) > 100 {
		name = name[:100]
	}
	secret = store.Token(32)
	if replace.Valid {
		pcID = replace.String
		if _, err := tx.Exec(`UPDATE pcs SET secret_hash = ?, name = ?, revoked_at = NULL WHERE pc_id = ?`, store.Hash(secret), name, pcID); err != nil {
			return "", "", false
		}
	} else {
		pcID = "pc-" + store.Token(9)
		if _, err := tx.Exec(`INSERT INTO pcs(pc_id, name, secret_hash, created_at) VALUES(?,?,?,?)`, pcID, name, store.Hash(secret), now); err != nil {
			return "", "", false
		}
	}
	if err := tx.Commit(); err != nil {
		return "", "", false
	}
	if replace.Valid {
		s.dropPC(pcID)
	}
	if s.d.Log != nil {
		s.d.Log.Info("pc paired", "pc_id", pcID) // never the code or the secret
	}
	return pcID, secret, true
}

func resultRows(r sql.Result, err error) (int64, error) {
	if err != nil || r == nil {
		return 0, err
	}
	return r.RowsAffected()
}

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	if ok, _ := s.limit.Allow("e:" + clientIP(r)); !ok {
		jsonErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if _, ok := s.authPC(r); !ok {
		jsonErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if EnrolHook == nil {
		jsonErr(w, http.StatusNotImplemented, "not_implemented")
		return
	}
	url, err := EnrolHook(r.Context())
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "enroll_failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]string{"url": url})
}
