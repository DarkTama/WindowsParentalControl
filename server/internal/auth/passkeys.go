package auth

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

// adminUser is the single WebAuthn user (fixed handle, any number of passkeys).
type adminUser struct {
	handle []byte
	creds  []webauthn.Credential
}

func (u *adminUser) WebAuthnID() []byte                         { return u.handle }
func (u *adminUser) WebAuthnName() string                       { return "admin" }
func (u *adminUser) WebAuthnDisplayName() string                { return "Admin" }
func (u *adminUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// loadUser reads the admin user and passkeys; create makes the user row on first use.
func loadUser(d app.Deps, create bool) (*adminUser, error) {
	u := &adminUser{}
	err := d.DB.QueryRow(`SELECT user_handle FROM admin_user WHERE id=1`).Scan(&u.handle)
	if errors.Is(err, sql.ErrNoRows) {
		if !create {
			return u, nil
		}
		h := make([]byte, 32)
		if _, err := rand.Read(h); err != nil {
			return nil, err
		}
		if _, err := d.DB.Exec(`INSERT OR IGNORE INTO admin_user(id, user_handle, created_at) VALUES(1,?,?)`, h, nowOf(d).Unix()); err != nil {
			return nil, err
		}
		if err := d.DB.QueryRow(`SELECT user_handle FROM admin_user WHERE id=1`).Scan(&u.handle); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	rows, err := d.DB.Query(`SELECT credential FROM passkeys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var blob []byte
		if err := rows.Scan(&blob); err != nil {
			return nil, err
		}
		var c webauthn.Credential
		if err := json.Unmarshal(blob, &c); err != nil {
			return nil, err
		}
		u.creds = append(u.creds, c)
	}
	return u, rows.Err()
}

func (s *Service) loginBegin(w http.ResponseWriter, r *http.Request) {
	if wait := s.failWait(s.ClientIP(r)); wait > 0 {
		tooSoon(w, wait)
		return
	}
	opts, sess, err := s.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		s.d.Log.Error("login begin", "err", err)
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	sess.Expires = zeroTime // we own expiry (single clock, injectable)
	s.putChallenge(challenge{session: *sess, kind: "login"})
	writeJSON(w, http.StatusOK, opts)
}

type loginFinishReq struct {
	Credential json.RawMessage `json:"credential"`
	Remember   bool            `json:"remember"`
}

func (s *Service) loginFinish(w http.ResponseWriter, r *http.Request) {
	ip := s.ClientIP(r)
	if wait := s.failWait(ip); wait > 0 {
		tooSoon(w, wait)
		return
	}
	var req loginFinishReq
	if !readJSON(w, r, &req) {
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(req.Credential)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	ch, ok := s.takeChallenge(parsed.Response.CollectedClientData.Challenge, "login")
	if !ok {
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	user, err := loadUser(s.d, false)
	if err != nil || len(user.handle) == 0 {
		s.loginFailed(w, ip, "no_user")
		return
	}
	cred, err := s.wa.ValidateDiscoverableLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
		if string(userHandle) != string(user.handle) {
			return nil, errors.New("unknown user handle")
		}
		return user, nil
	}, ch.session, parsed)
	if err != nil {
		s.loginFailed(w, ip, "verify")
		return
	}
	if cred.Authenticator.CloneWarning {
		audit(s.d, "ip:"+ip, "login.clone_warning", "")
		s.d.Log.Warn("passkey sign counter went backwards", "ip", ip)
		s.loginFailed(w, ip, "clone")
		return
	}
	blob, _ := json.Marshal(cred)
	if _, err := s.d.DB.Exec(`UPDATE passkeys SET credential=?, last_used_at=? WHERE credential_id=?`, blob, nowOf(s.d).Unix(), cred.ID); err != nil {
		s.d.Log.Error("update passkey", "err", err)
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	purgeExpired(s.d)
	if err := s.startSession(w, r, req.Remember); err != nil {
		s.d.Log.Error("start session", "err", err)
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	s.clearFail(ip)
	audit(s.d, "admin", "login.ok", "")
	s.notifyNewSession(r, req.Remember)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Service) loginFailed(w http.ResponseWriter, ip, why string) {
	s.noteFail(ip)
	audit(s.d, "ip:"+ip, "login.fail", why)
	s.d.Log.Warn("passkey login failed", "ip", ip, "why", why)
	fail(w, http.StatusUnauthorized, "login")
}

func tooSoon(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	fail(w, http.StatusTooManyRequests, "slow_down")
}

// ---- enrolment ----

type enrolReq struct {
	Token      string          `json:"token"`
	Name       string          `json:"name"`
	Credential json.RawMessage `json:"credential"`
	Remember   bool            `json:"remember"`
}

func (s *Service) enrollBegin(w http.ResponseWriter, r *http.Request) {
	var req enrolReq
	if !readJSON(w, r, &req) {
		return
	}
	if !s.tokenValid(req.Token) {
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	user, err := loadUser(s.d, true)
	if err != nil {
		s.d.Log.Error("load user", "err", err)
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	excl := make([]protocol.CredentialDescriptor, 0, len(user.creds))
	for _, c := range user.creds {
		excl = append(excl, protocol.CredentialDescriptor{Type: protocol.PublicKeyCredentialType, CredentialID: c.ID})
	}
	opts, sess, err := s.wa.BeginRegistration(user,
		webauthn.WithCredentialParameters(credParams),
		webauthn.WithExclusions(excl),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
	)
	if err != nil {
		s.d.Log.Error("enroll begin", "err", err)
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	sess.Expires = zeroTime
	s.putChallenge(challenge{session: *sess, kind: "enroll", tokenHash: store.Hash(req.Token)})
	writeJSON(w, http.StatusOK, opts)
}

func (s *Service) enrollFinish(w http.ResponseWriter, r *http.Request) {
	var req enrolReq
	if !readJSON(w, r, &req) {
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(req.Credential)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	ch, ok := s.takeChallenge(parsed.Response.CollectedClientData.Challenge, "enroll")
	if !ok || ch.tokenHash != store.Hash(req.Token) {
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	user, err := loadUser(s.d, true)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	cred, err := s.wa.CreateCredential(user, ch.session, parsed)
	if err != nil {
		s.d.Log.Warn("enrol verify failed", "ip", s.ClientIP(r))
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) > 60 {
		name = name[:60]
	}
	blob, _ := json.Marshal(cred)
	now := nowOf(s.d).Unix()
	tx, err := s.d.DB.Begin()
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	defer tx.Rollback()
	// The token is consumed in one statement; a second use or a late one matches no row.
	res, err := tx.Exec(`UPDATE enroll_tokens SET used_at=? WHERE token_hash=? AND used_at IS NULL AND expires_at>?`, now, store.Hash(req.Token), now)
	if n, _ := res.RowsAffected(); err != nil || n != 1 {
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	if _, err := tx.Exec(`INSERT INTO passkeys(credential_id, name, credential, created_at) VALUES(?,?,?,?)`, cred.ID, name, blob, now); err != nil {
		fail(w, http.StatusBadRequest, "invalid")
		return
	}
	if err := tx.Commit(); err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	audit(s.d, "admin", "passkey.add", name)
	if OnAdminEnrolled != nil {
		OnAdminEnrolled(r.Context())
	}
	// The holder of a valid single-use token just proved a passkey: sign this browser in, as loginFinish does.
	if err := s.startSession(w, r, req.Remember); err != nil {
		s.d.Log.Error("start session after enrol", "err", err)
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	s.notifyNewSession(r, req.Remember)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Service) tokenValid(raw string) bool {
	if raw == "" || len(raw) > 128 {
		return false
	}
	var one int
	err := s.d.DB.QueryRow(`SELECT 1 FROM enroll_tokens WHERE token_hash=? AND used_at IS NULL AND expires_at>?`, store.Hash(raw), nowOf(s.d).Unix()).Scan(&one)
	return err == nil
}

// NewEnrolToken creates a single-use enrolment token (20 random bytes, valid 10 minutes, stored hashed).
// source records who asked: admin-invite, pc or admin.
func NewEnrolToken(d app.Deps, source string) (string, error) {
	raw := store.Token(20)
	now := nowOf(d)
	life := d.Limits.EnrollToken
	if life == 0 {
		life = 10 * time.Minute
	}
	_, err := d.DB.Exec(`INSERT INTO enroll_tokens(token_hash, created_at, expires_at, source) VALUES(?,?,?,?)`,
		store.Hash(raw), now.Unix(), now.Add(life).Unix(), source)
	if err != nil {
		return "", err
	}
	audit(d, source, "enroll.create", "")
	return raw, nil
}

// EnrolURL is the link the parent opens: the token sits in the fragment so no log or referrer sees it.
func EnrolURL(origin, token string) string {
	return strings.TrimRight(origin, "/") + "/enroll#" + token
}

// notifyNewSession tells the PC an admin session started (best effort; the PC
// may be off). It carries no secret.
func (s *Service) notifyNewSession(r *http.Request, remember bool) {
	if s.d.Tunnel == nil {
		return
	}
	go func(ip, ua string) {
		ctx, cancel := ctxTimeout()
		defer cancel()
		s.d.Tunnel.Notify(ctx, "admin.session.started", map[string]any{"remember": remember, "ip": ip, "userAgent": ua})
	}(ipPrefix(s.ClientIP(r)), truncate(r.UserAgent(), 120))
}
