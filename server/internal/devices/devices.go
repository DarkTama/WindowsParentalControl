// Package devices holds link tokens, linked phones and revoke (Task 5).
//
// Everything secret (link tokens, device keys) is stored as a SHA-256 hash.
// Revoking never depends on the PC: it is one row update here.
package devices

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/ratelimit"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

// CookieName is the child's device cookie.
const CookieName = "__Host-pc_device"

// Device statuses.
const (
	StatusActive  = "active"
	StatusPending = "pending"
	StatusRevoked = "revoked"
	// A phone that asked to link and did not get in. None of them has any
	// access (Identify treats them like revoked); the row stays so the phone
	// can say what happened to its request.
	StatusDeclined   = "declined"   // the admin said no (decline_reason may hold why)
	StatusExpired    = "expired"    // nobody decided within PendingDeviceTTL
	StatusSuperseded = "superseded" // a newer scan for the same child replaced it
)

// MaxDeclineReason is the longest reason (in runes) a decline keeps.
const MaxDeclineReason = 200

// dead reports whether a status is one that has no access and is final.
func dead(status string) bool {
	switch status {
	case StatusRevoked, StatusDeclined, StatusExpired, StatusSuperseded:
		return true
	}
	return false
}

// cleanReason trims a decline reason and caps it at MaxDeclineReason runes.
func cleanReason(r string) string {
	r = strings.TrimSpace(r)
	if utf8.RuneCountInString(r) > MaxDeclineReason {
		r = string([]rune(r)[:MaxDeclineReason])
	}
	return strings.TrimSpace(r)
}

// Device kinds.
const (
	KindPhone = "phone"
	KindPC    = "pc"
)

// PendingDeviceTTL is how long a pending phone waits for approval before expiring.
const PendingDeviceTTL = 7 * 24 * time.Hour

// RPC error codes (the text of the error the PC receives).
const (
	CodeDeviceCap  = "device_cap"
	CodeLinkRate   = "link_rate"
	CodeBadArgs    = "bad_args"
	CodeNotFound   = "not_found"
	CodeLinkFailed = "link_invalid" // the single generic redeem failure
)

// Error carries a code the PC or the page maps to a message.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

// RequireAdmin guards the admin routes. Task 4's auth package sets it when it
// registers; until then every admin route answers 401 (fail closed).
var RequireAdmin = func(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized"})
	})
}

// Default is the service Register created, for the proxy code that needs
// Identify and for the tunnel's RPC dispatch (Handlers).
var Default *Service

// OnCredentialGone runs when a device is revoked or expires.
var OnCredentialGone func(credentialID string)

// PendingEvent describes a newly redeemed device awaiting parent approval.
type PendingEvent struct {
	DeviceID      string
	PCID          string
	ChildSid      string
	ChildName     string
	DeviceName    string
	OldDeviceName string
	PersonID      int64
	ReplacesOld   bool
	CreatedAt     int64 // unix seconds of the scan
}

// Service is the linking and device logic.
type Service struct {
	d         app.Deps
	redeemLim *ratelimit.Limiter // 5 redeems per 10 minutes per IP
	peekLim   *ratelimit.Limiter

	codeMu    sync.Mutex
	codeFails map[string][]time.Time // failed code lookups per IP, within codeFailWindow

	OnCredentialGone        func(credentialID string)
	OnPending               func(ctx context.Context, ev PendingEvent)
	OnApproved              func(ctx context.Context, deviceID string)
	OnRevoked               func(ctx context.Context, deviceID string)
	OnPendingExpired        func(ctx context.Context, deviceID string)
	OnDeclined              func(ctx context.Context, deviceID, reason string)
	OnSuperseded            func(ctx context.Context, deviceID string)
	BeforeApproveRevokeHook func() error
}

// At most this many wrong codes per IP per window, then 429. Guessing 6 digits
// inside two minutes must stay hopeless: 5 tries in 10 minutes is 5 in a million
// per live code, per address.
const (
	codeFailMax    = 5
	codeFailWindow = 10 * time.Minute
)

// New builds the service.
func New(d app.Deps) *Service {
	return &Service{
		d:         d,
		redeemLim: ratelimit.New(5.0/600.0, 5),
		peekLim:   ratelimit.New(30.0/600.0, 30),
		codeFails: map[string][]time.Time{},
	}
}

func (s *Service) now() time.Time {
	if s.d.Now != nil {
		return s.d.Now()
	}
	return time.Now()
}

// ---- RPC from the PC ----

// RPCFunc handles one tunnel call from the PC. pcID is the authenticated PC.
type RPCFunc func(ctx context.Context, pcID string, args json.RawMessage) (any, error)

// Handlers are the ops the tunnel server dispatches to this package.
func (s *Service) Handlers() map[string]RPCFunc {
	return map[string]RPCFunc{
		"link.create":     s.rpcLinkCreate,
		"devices.list":    s.rpcDevicesList,
		"devices.revoke":  s.rpcDevicesRevoke,
		"devices.approve": s.rpcDevicesApprove,
	}
}

type linkCreateArgs struct {
	ChildSid        string `json:"childSid"`
	ChildName       string `json:"childName"`
	RequireApproval bool   `json:"requireApproval"`
}

// LinkCreateResult is the reply of link.create.
type LinkCreateResult struct {
	URL       string `json:"url"`
	Code      string `json:"code"` // 6 digits, same life and single use as the token in URL
	ExpiresAt int64  `json:"expiresAt"`
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newLinkToken() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return b32.EncodeToString(b)
}

// newLinkCode returns six random digits.
func newLinkCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	d := n.String()
	return strings.Repeat("0", 6-len(d)) + d
}

// normCode keeps the digits of what a person typed ("123 456"), or "" when it
// is not exactly six digits.
func normCode(c string) string {
	var b strings.Builder
	for _, r := range c {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == ' ':
		default:
			return ""
		}
	}
	if b.Len() != 6 {
		return ""
	}
	return b.String()
}

func (s *Service) rpcLinkCreate(ctx context.Context, pcID string, raw json.RawMessage) (any, error) {
	var a linkCreateArgs
	if err := json.Unmarshal(raw, &a); err != nil || a.ChildSid == "" {
		return nil, &Error{CodeBadArgs}
	}
	return s.CreateLink(ctx, pcID, a.ChildSid, a.ChildName, a.RequireApproval, s.d.Limits.LinkToken)
}

// CreateLink generates a single-use link token and 6-digit code with lifetime ttl.
func (s *Service) CreateLink(ctx context.Context, pcID, childSid, childName string, requireApproval bool, ttl time.Duration) (LinkCreateResult, error) {
	if pcID == "" || childSid == "" {
		return LinkCreateResult{}, &Error{CodeBadArgs}
	}
	if ttl <= 0 {
		ttl = s.d.Limits.LinkToken
	}
	now := s.now().Unix()
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return LinkCreateResult{}, err
	}
	defer tx.Rollback()

	if childName != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO children(pc_id, sid, name) VALUES(?,?,?)
			ON CONFLICT(pc_id, sid) DO UPDATE SET name=excluded.name`, pcID, childSid, childName); err != nil {
			return LinkCreateResult{}, err
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE pc_id=? AND child_sid=? AND kind='phone' AND status IN ('active','pending')`,
		pcID, childSid).Scan(&n); err != nil {
		return LinkCreateResult{}, err
	}
	if n >= s.d.Limits.DevicesPerChild {
		return LinkCreateResult{}, &Error{CodeDeviceCap}
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM link_tokens WHERE pc_id=? AND child_sid=? AND created_at>?`,
		pcID, childSid, now-3600).Scan(&n); err != nil {
		return LinkCreateResult{}, err
	}
	if n >= s.d.Limits.LinkTokensPerHr {
		return LinkCreateResult{}, &Error{CodeLinkRate}
	}
	// A new token replaces any older open one for this child.
	if _, err := tx.ExecContext(ctx, `UPDATE link_tokens SET used_at=? WHERE pc_id=? AND child_sid=? AND used_at IS NULL`,
		now, pcID, childSid); err != nil {
		return LinkCreateResult{}, err
	}
	tok := newLinkToken()
	exp := now + int64(ttl/time.Second)
	// Unique among live tokens, so a code names exactly one of them.
	var code, codeHash string
	for i := 0; ; i++ {
		if i == 50 {
			return LinkCreateResult{}, &Error{CodeLinkRate}
		}
		code = newLinkCode()
		codeHash = store.Hash(code)
		var live int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM link_tokens WHERE code_hash=? AND used_at IS NULL AND expires_at>?`,
			codeHash, now).Scan(&live); err != nil {
			return LinkCreateResult{}, err
		}
		if live == 0 {
			break
		}
	}
	appr := 0
	if requireApproval {
		appr = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO link_tokens(token_hash, pc_id, child_sid, created_at, expires_at, require_approval, code_hash)
		VALUES(?,?,?,?,?,?,?)`, store.Hash(tok), pcID, childSid, now, exp, appr, codeHash); err != nil {
		return LinkCreateResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return LinkCreateResult{}, err
	}
	return LinkCreateResult{URL: s.d.Cfg.Origin + "/link#" + tok, Code: code, ExpiresAt: exp}, nil
}

// DeviceInfo is one entry of devices.list.
type DeviceInfo struct {
	ID           string `json:"id"`
	ChildSid     string `json:"childSid"`
	ChildName    string `json:"childName"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Status       string `json:"status"`
	PersonID     *int64 `json:"personId"`
	PendingSince *int64 `json:"pendingSince,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
	LastSeenAt   *int64 `json:"lastSeenAt"`
	Revoked      bool   `json:"revoked"`
}

// List returns devices, newest first; pcID "" means every PC.
func (s *Service) List(ctx context.Context, pcID string) ([]DeviceInfo, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT d.device_id, d.child_sid, COALESCE(c.name,''), d.name, d.kind, d.status, d.person_id, d.created_at, d.last_seen_at
		FROM devices d LEFT JOIN children c ON c.pc_id=d.pc_id AND c.sid=d.child_sid
		WHERE (?1='' OR d.pc_id=?1) ORDER BY d.created_at DESC, d.device_id`, pcID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceInfo{}
	for rows.Next() {
		var di DeviceInfo
		var seen, person sql.NullInt64
		if err := rows.Scan(&di.ID, &di.ChildSid, &di.ChildName, &di.Name, &di.Kind, &di.Status, &person, &di.CreatedAt, &seen); err != nil {
			return nil, err
		}
		if person.Valid {
			p := person.Int64
			di.PersonID = &p
		}
		if di.Status == StatusPending {
			ps := di.CreatedAt
			di.PendingSince = &ps
		}
		if seen.Valid {
			v := seen.Int64
			di.LastSeenAt = &v
		}
		di.Revoked = dead(di.Status)
		out = append(out, di)
	}
	return out, rows.Err()
}

func (s *Service) rpcDevicesList(ctx context.Context, pcID string, _ json.RawMessage) (any, error) {
	return s.List(ctx, pcID)
}

type idArgs struct {
	ID string `json:"id"`
}

func (s *Service) rpcDevicesRevoke(ctx context.Context, _ string, raw json.RawMessage) (any, error) {
	var a idArgs
	if json.Unmarshal(raw, &a) != nil || a.ID == "" {
		return nil, &Error{CodeBadArgs}
	}
	return map[string]bool{"ok": true}, s.Revoke(ctx, a.ID)
}

func (s *Service) rpcDevicesApprove(ctx context.Context, _ string, raw json.RawMessage) (any, error) {
	var a idArgs
	if json.Unmarshal(raw, &a) != nil || a.ID == "" {
		return nil, &Error{CodeBadArgs}
	}
	if err := s.Approve(ctx, a.ID); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

// Approve activates a pending device and revokes any existing active phone for
// the same child in a single transaction, then notifies the PC and drops the
// old credential's push subscriptions and live sockets.
func (s *Service) Approve(ctx context.Context, id string) error {
	now := s.now().Unix()
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pcID, sid, name, kind string
	err = tx.QueryRowContext(ctx, `SELECT pc_id, child_sid, name, kind FROM devices WHERE device_id=? AND status='pending'`, id).
		Scan(&pcID, &sid, &name, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return &Error{CodeNotFound}
	}
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE devices SET status='active' WHERE device_id=? AND status='pending'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &Error{CodeNotFound}
	}
	if s.BeforeApproveRevokeHook != nil {
		if err := s.BeforeApproveRevokeHook(); err != nil {
			return err
		}
	}
	type revokedDev struct {
		id, name string
	}
	var oldDevs []revokedDev
	if kind == KindPhone {
		rows, err := tx.QueryContext(ctx, `SELECT device_id, name FROM devices WHERE pc_id=? AND child_sid=? AND kind='phone' AND status='active' AND device_id!=?`,
			pcID, sid, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var od revokedDev
			if err := rows.Scan(&od.id, &od.name); err != nil {
				rows.Close()
				return err
			}
			oldDevs = append(oldDevs, od)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(oldDevs) > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET status='revoked', revoked_at=? WHERE pc_id=? AND child_sid=? AND kind='phone' AND status='active' AND device_id!=?`,
				now, pcID, sid, id); err != nil {
				return err
			}
		}
	}
	var superseded []string
	if kind == KindPhone {
		superseded, err = supersedePending(ctx, tx, pcID, sid, id, now)
		if err != nil {
			return err
		}
	}
	var childName string
	_ = tx.QueryRowContext(ctx, `SELECT name FROM children WHERE pc_id=? AND sid=?`, pcID, sid).Scan(&childName)
	if err := tx.Commit(); err != nil {
		return err
	}

	s.audit("devices", "device.approved", id)
	s.notify("device.linked", map[string]any{"childSid": sid, "childName": childName, "deviceId": id, "deviceName": name, "pending": false})
	for _, od := range oldDevs {
		s.audit("devices", "device.revoked", od.id)
		s.fireCredentialGone(od.id)
		s.notify("device.revoked", map[string]string{"childSid": sid, "deviceId": od.id, "deviceName": od.name})
	}
	s.afterSuperseded(ctx, sid, superseded)
	if s.OnApproved != nil {
		s.OnApproved(ctx, id)
	}
	return nil
}

// supersedePending marks every other pending phone of the child superseded, in
// the caller's transaction, and returns their ids.
func supersedePending(ctx context.Context, tx *sql.Tx, pcID, sid, keep string, now int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `UPDATE devices SET status='superseded', revoked_at=? WHERE pc_id=? AND child_sid=? AND kind='phone' AND status='pending' AND device_id!=?
		RETURNING device_id`, now, pcID, sid, keep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			return nil, err
		}
		ids = append(ids, x)
	}
	return ids, rows.Err()
}

// afterSuperseded runs the side effects of supersedePending once it committed.
func (s *Service) afterSuperseded(ctx context.Context, sid string, ids []string) {
	for _, x := range ids {
		s.audit("devices", "device.superseded", x)
		s.fireCredentialGone(x)
		s.notify("device.revoked", map[string]string{"childSid": sid, "deviceId": x})
		if s.OnSuperseded != nil {
			s.OnSuperseded(ctx, x)
		}
	}
}

// Revoke ends a device at once. It works with the PC off; the PC is told
// afterwards on a best effort basis. A device that was still pending is
// declined (without a reason) instead, so its phone can say so.
func (s *Service) Revoke(ctx context.Context, id string) error {
	return s.end(ctx, id, "", false)
}

// Decline refuses a pending device and keeps the admin's optional reason (trimmed,
// at most MaxDeclineReason runes) for the phone's status screen. A device that
// is not pending is not found.
func (s *Service) Decline(ctx context.Context, id, reason string) error {
	return s.end(ctx, id, cleanReason(reason), true)
}

func (s *Service) end(ctx context.Context, id, reason string, pendingOnly bool) error {
	var pcID, sid, name, status string
	where := `status IN ('active','pending')`
	if pendingOnly {
		where = `status='pending'`
	}
	err := s.d.DB.QueryRowContext(ctx, `UPDATE devices SET
			status=CASE status WHEN 'pending' THEN 'declined' ELSE 'revoked' END,
			decline_reason=CASE status WHEN 'pending' THEN NULLIF(?,'') ELSE NULL END,
			revoked_at=?
		WHERE device_id=? AND `+where+`
		RETURNING pc_id, child_sid, name, status`, reason, s.now().Unix(), id).Scan(&pcID, &sid, &name, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return &Error{CodeNotFound}
	}
	if err != nil {
		return err
	}
	declined := status == StatusDeclined
	if declined {
		s.audit("devices", "device.declined", id)
	} else {
		s.audit("devices", "device.revoked", id)
	}
	s.fireCredentialGone(id)
	s.notify("device.revoked", map[string]string{"childSid": sid, "deviceId": id, "deviceName": name})
	switch {
	case declined && s.OnDeclined != nil:
		s.OnDeclined(ctx, id, reason)
	case s.OnRevoked != nil:
		s.OnRevoked(ctx, id)
	}
	return nil
}

func (s *Service) fireCredentialGone(id string) {
	if id == "" {
		return
	}
	if s.OnCredentialGone != nil {
		s.OnCredentialGone(id)
	} else if OnCredentialGone != nil {
		OnCredentialGone(id)
	}
}

func (s *Service) audit(actor, action, detail string) {
	_, _ = s.d.DB.Exec(`INSERT INTO audit(at, actor, action, detail) VALUES(?,?,?,?)`, s.now().Unix(), actor, action, detail)
}

func (s *Service) notify(op string, args any) {
	if s.d.Tunnel == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.d.Tunnel.Notify(ctx, op, args); err != nil && s.d.Log != nil {
		s.d.Log.Info("notify pc failed", "op", op, "err", err.Error())
	}
}

// ---- identity ----

// Identify checks the device cookie. It rejects unknown, revoked, pending and
// idle devices, clears the cookie when the device is gone for good, and
// refreshes last_seen_at and the cookie lifetime. w may be nil.
func (s *Service) Identify(w http.ResponseWriter, r *http.Request) (childSid, deviceID string, ok bool) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return "", "", false
	}
	now := s.now()
	var status, kind string
	var created int64
	var seen, expires sql.NullInt64
	err = s.d.DB.QueryRowContext(r.Context(), `SELECT device_id, child_sid, status, created_at, last_seen_at, kind, expires_at FROM devices WHERE key_hash=?`,
		store.Hash(c.Value)).Scan(&deviceID, &childSid, &status, &created, &seen, &kind, &expires)
	if err != nil {
		s.clearCookie(w)
		return "", "", false
	}
	switch status {
	case StatusPending:
		// No access yet. The cookie stays: the phone's status screen needs it.
		if kind == KindPhone && now.Unix()-created >= int64(PendingDeviceTTL/time.Second) {
			s.expirePending(r.Context(), deviceID)
		}
		return "", "", false
	case StatusDeclined, StatusExpired, StatusSuperseded:
		// No access, but the cookie stays so the phone can still ask what became
		// of its request (/api/vps/link/status) until it taps "Coba lagi".
		return "", "", false
	case StatusActive:
	default:
		s.clearCookie(w)
		return "", "", false
	}
	if expires.Valid && now.Unix() >= expires.Int64 {
		res, err := s.d.DB.ExecContext(r.Context(), `UPDATE devices SET status='revoked', revoked_at=? WHERE device_id=? AND status='active'`, now.Unix(), deviceID)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				s.fireCredentialGone(deviceID)
			}
		}
		s.clearCookie(w)
		return "", "", false
	}
	last := created
	if seen.Valid {
		last = seen.Int64
	}
	idle := time.Duration(s.d.Cfg.DeviceIdleDays) * 24 * time.Hour
	if idle > 0 && now.Sub(time.Unix(last, 0)) > idle {
		_, _ = s.d.DB.Exec(`UPDATE devices SET status='revoked', revoked_at=? WHERE device_id=? AND status='active'`, now.Unix(), deviceID)
		s.fireCredentialGone(deviceID)
		s.clearCookie(w)
		return "", "", false
	}
	if now.Unix()-last >= 60 {
		// Conditional, so a revoke that landed since the SELECT is not undone.
		res, err := s.d.DB.Exec(`UPDATE devices SET last_seen_at=? WHERE device_id=? AND status='active'`, now.Unix(), deviceID)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				s.clearCookie(w)
				return "", "", false
			}
		}
	}
	if w != nil {
		if expires.Valid {
			left := time.Unix(expires.Int64, 0).Sub(now)
			if left > 0 {
				s.SetDeviceCookie(w, c.Value, left)
			}
		} else {
			s.setCookie(w, c.Value)
		}
	}
	return childSid, deviceID, true
}

// SetDeviceCookie writes the device cookie with the given max-age.
func (s *Service) SetDeviceCookie(w http.ResponseWriter, value string, maxAge time.Duration) {
	sec := int(maxAge / time.Second)
	if sec < 1 {
		sec = 1
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: value, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: sec})
}

func (s *Service) setCookie(w http.ResponseWriter, value string) {
	s.SetDeviceCookie(w, value, s.d.Limits.DeviceCookie)
}

func (s *Service) clearCookie(w http.ResponseWriter) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

// expirePending turns one overdue pending phone into expired. It reports whether
// this call did it (another caller may have been first).
func (s *Service) expirePending(ctx context.Context, id string) bool {
	res, err := s.d.DB.ExecContext(ctx, `UPDATE devices SET status='expired', revoked_at=? WHERE device_id=? AND status='pending'`, s.now().Unix(), id)
	if err != nil {
		return false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false
	}
	s.audit("devices", "device.pending_expired", id)
	s.fireCredentialGone(id)
	if s.OnPendingExpired != nil {
		s.OnPendingExpired(ctx, id)
	}
	return true
}

// SweepPending expires pending phone links older than 7 days.
func (s *Service) SweepPending(ctx context.Context) (int, error) {
	now := s.now().Unix()
	cut := now - int64(PendingDeviceTTL/time.Second)
	rows, err := s.d.DB.QueryContext(ctx, `SELECT device_id, pc_id, child_sid, name FROM devices WHERE kind='phone' AND status='pending' AND created_at<=?`, cut)
	if err != nil {
		return 0, err
	}
	type item struct{ id, pcID, sid, name string }
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.pcID, &it.sid, &it.name); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	count := 0
	for _, it := range items {
		if s.expirePending(ctx, it.id) {
			count++
			s.notify("device.revoked", map[string]string{"childSid": it.sid, "deviceId": it.id, "deviceName": it.name})
		}
	}
	return count, nil
}

// SweepExpiredPC revokes expired PC-session devices.
func (s *Service) SweepExpiredPC(ctx context.Context) (int, error) {
	now := s.now().Unix()
	rows, err := s.d.DB.QueryContext(ctx, `SELECT device_id FROM devices WHERE kind='pc' AND status='active' AND expires_at IS NOT NULL AND expires_at<=?`, now)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	count := 0
	for _, id := range ids {
		res, err := s.d.DB.ExecContext(ctx, `UPDATE devices SET status='revoked', revoked_at=? WHERE device_id=? AND status='active'`, now, id)
		if err != nil {
			return count, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			count++
			s.fireCredentialGone(id)
		}
	}
	return count, nil
}

// StartSweeper runs the hourly pending-device expiry sweep and daily PC-session
// expiry sweep until ctx is cancelled.
func (s *Service) StartSweeper(ctx context.Context) {
	go func() {
		hourly := time.NewTicker(time.Hour)
		daily := time.NewTicker(24 * time.Hour)
		defer hourly.Stop()
		defer daily.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-hourly.C:
				_, _ = s.SweepPending(ctx)
			case <-daily.C:
				_, _ = s.SweepExpiredPC(ctx)
			}
		}
	}()
}

// ---- HTTP ----

// Register mounts the linking and device routes and publishes Default.
func Register(mux *http.ServeMux, d app.Deps) {
	s := New(d)
	Default = s
	s.Mount(mux)
	for op, h := range s.Handlers() {
		tunnel.RegisterOp(op, tunnel.OpHandler(h))
	}
	tunnel.Identify = s.Compose
}

// AdminSession reports whether the request carries a valid admin session.
// Task 4's auth package sets it; nil means nobody is admin.
var AdminSession func(r *http.Request) bool

// Compose is the tunnel's Identify: an admin session wins, then a linked
// child device, else anon. The tunnel passes no ResponseWriter, so a rejected
// cookie is not cleared here; the next page load through Identify(w, r) does.
func (s *Service) Compose(r *http.Request) app.Identity {
	if AdminSession != nil && AdminSession(r) {
		return app.Identity{Role: "admin"}
	}
	if sid, id, ok := s.Identify(nil, r); ok {
		return app.Identity{Role: "child", ChildSid: sid, DeviceID: id}
	}
	return app.Identity{Role: "anon"}
}

// Mount registers the routes on mux.
func (s *Service) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /link", s.servePage("link.html"))
	mux.HandleFunc("GET /v/unlinked.html", s.serveUnlinked)
	for _, f := range []string{"link.js", "unlinked.js", "link.css"} {
		mux.HandleFunc("GET /v/"+f, s.servePage(f))
	}
	mux.HandleFunc("POST /api/vps/link/peek", s.handlePeek)
	mux.HandleFunc("POST /api/vps/link/redeem", s.handleRedeem)
	mux.HandleFunc("GET /api/vps/link/status", s.handleLinkStatus)
	mux.HandleFunc("POST /api/vps/link/reset", s.handleLinkReset)
	mux.Handle("GET /api/vps/devices", RequireAdmin(http.HandlerFunc(s.handleList)))
	mux.Handle("POST /api/vps/devices/revoke", RequireAdmin(http.HandlerFunc(s.handleRevoke)))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// sameOrigin is the CSRF check of spec section 3: Origin equals the site
// origin, or without Origin, Sec-Fetch-Site says same-origin.
func (s *Service) sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return o == s.d.Cfg.Origin
	}
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

func (s *Service) clientIP(r *http.Request) string {
	if s.d.Cfg.TLSMode == "proxy" {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1]) // the entry our own proxy appended
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func limitOK(w http.ResponseWriter, l *ratelimit.Limiter, key string) bool {
	ok, wait := l.Allow(key)
	if ok {
		return true
	}
	w.Header().Set("Retry-After", itoa(int(wait.Seconds())+1))
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"code": "rate_limited"})
	return false
}

func itoa(n int) string { return string(appendInt(nil, n)) }

func appendInt(b []byte, n int) []byte {
	if n >= 10 {
		b = appendInt(b, n/10)
	}
	return append(b, byte('0'+n%10))
}

func (s *Service) servePage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := pageFS.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ct := "text/html; charset=utf-8"
		switch {
		case strings.HasSuffix(name, ".js"):
			ct = "text/javascript; charset=utf-8"
		case strings.HasSuffix(name, ".css"):
			ct = "text/css; charset=utf-8"
		case strings.HasSuffix(name, ".json"):
			ct = "application/json; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	}
}

type tokenBody struct {
	Token      string `json:"token"`
	Code       string `json:"code"`
	DeviceName string `json:"deviceName"`
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	return json.NewDecoder(r.Body).Decode(v) == nil
}

// codeBlocked reports whether this IP used up its wrong-code allowance; it
// answers 429 itself when so.
func (s *Service) codeBlocked(w http.ResponseWriter, ip string) bool {
	s.codeMu.Lock()
	recent := s.recentFails(ip)
	s.codeMu.Unlock()
	if recent < codeFailMax {
		return false
	}
	w.Header().Set("Retry-After", itoa(int(codeFailWindow/time.Second)))
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"code": "rate_limited"})
	return true
}

func (s *Service) recentFails(ip string) int {
	cut := s.now().Add(-codeFailWindow)
	kept := s.codeFails[ip][:0]
	for _, at := range s.codeFails[ip] {
		if at.After(cut) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(s.codeFails, ip)
	} else {
		s.codeFails[ip] = kept
	}
	return len(kept)
}

func (s *Service) noteCodeFail(ip string) {
	s.codeMu.Lock()
	defer s.codeMu.Unlock()
	s.recentFails(ip) // prune
	s.codeFails[ip] = append(s.codeFails[ip], s.now())
}

// lookup returns the column and hash that name the link: the code when one is
// given, else the token. ok is false when the input cannot name anything.
func (b tokenBody) lookup() (col, hash string, isCode, ok bool) {
	if b.Code != "" {
		c := normCode(b.Code)
		if c == "" {
			return "", "", true, false
		}
		return "code_hash", store.Hash(c), true, true
	}
	if b.Token == "" {
		return "", "", false, false
	}
	return "token_hash", store.Hash(normToken(b.Token)), false, true
}

func normToken(t string) string { return strings.ToUpper(strings.TrimSpace(t)) }

func fail(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"code": CodeLinkFailed})
}

// handlePeek tells the page the child's name for a token without using it up.
func (s *Service) handlePeek(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"code": "forbidden"})
		return
	}
	if !limitOK(w, s.peekLim, s.clientIP(r)) {
		return
	}
	var b tokenBody
	if !readBody(w, r, &b) {
		writeJSON(w, http.StatusNotFound, map[string]string{"code": CodeLinkFailed})
		return
	}
	col, hash, isCode, ok := b.lookup()
	ip := s.clientIP(r)
	if isCode && s.codeBlocked(w, ip) {
		return
	}
	if !ok {
		if isCode {
			s.noteCodeFail(ip)
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"code": CodeLinkFailed})
		return
	}
	var name string
	err := s.d.DB.QueryRowContext(r.Context(), `SELECT COALESCE(c.name,'') FROM link_tokens t
		LEFT JOIN children c ON c.pc_id=t.pc_id AND c.sid=t.child_sid
		WHERE t.`+col+`=? AND t.used_at IS NULL AND t.expires_at>?`, hash, s.now().Unix()).Scan(&name)
	if err != nil {
		if isCode {
			s.noteCodeFail(ip)
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"code": CodeLinkFailed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"childName": name, "deviceName": suggestDeviceName(r.UserAgent())})
}

func suggestDeviceName(ua string) string {
	os := "Phone"
	switch {
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "iPhone"):
		os = "iPhone"
	case strings.Contains(ua, "iPad"):
		os = "iPad"
	}
	br := ""
	switch {
	case strings.Contains(ua, "Firefox"):
		br = "Firefox"
	case strings.Contains(ua, "Edg"):
		br = "Edge"
	case strings.Contains(ua, "Chrome") || strings.Contains(ua, "CriOS"):
		br = "Chrome"
	case strings.Contains(ua, "Safari"):
		br = "Safari"
	}
	if br == "" {
		return os
	}
	return os + " " + br
}

func cleanDeviceName(n, ua string) string {
	n = strings.TrimSpace(n)
	var b strings.Builder
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	n = b.String()
	for utf8.RuneCountInString(n) > 40 {
		_, sz := utf8.DecodeLastRuneInString(n)
		n = n[:len(n)-sz]
	}
	if n == "" {
		return suggestDeviceName(ua)
	}
	return n
}

// handleRedeem turns a token into a device. Every failure of the token itself
// answers the same generic 400, so a guesser learns nothing.
func (s *Service) handleRedeem(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"code": "forbidden"})
		return
	}
	if !limitOK(w, s.redeemLim, s.clientIP(r)) {
		return
	}
	var b tokenBody
	if !readBody(w, r, &b) {
		fail(w)
		return
	}
	col, hash, isCode, ok := b.lookup()
	ip := s.clientIP(r)
	if isCode && s.codeBlocked(w, ip) {
		return
	}
	if !ok {
		if isCode {
			s.noteCodeFail(ip)
		}
		fail(w)
		return
	}
	now := s.now().Unix()
	tx, err := s.d.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w)
		return
	}
	defer tx.Rollback()

	var pcID, sid string
	var approval int
	err = tx.QueryRowContext(r.Context(), `UPDATE link_tokens SET used_at=? WHERE `+col+`=? AND used_at IS NULL AND expires_at>?
		RETURNING pc_id, child_sid, require_approval`, now, hash, now).Scan(&pcID, &sid, &approval)
	if err != nil {
		if isCode {
			s.noteCodeFail(ip)
		}
		fail(w)
		return
	}
	var activePhoneCount int
	var oldDeviceName string
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM devices WHERE pc_id=? AND child_sid=? AND kind='phone' AND status='active'`,
		pcID, sid).Scan(&activePhoneCount); err != nil {
		fail(w)
		return
	}
	if activePhoneCount > 0 {
		_ = tx.QueryRowContext(r.Context(), `SELECT name FROM devices WHERE pc_id=? AND child_sid=? AND kind='phone' AND status='active' ORDER BY created_at DESC LIMIT 1`,
			pcID, sid).Scan(&oldDeviceName)
	}
	status := StatusActive
	if approval == 1 || activePhoneCount > 0 {
		status = StatusPending
	}
	// A new pending link replaces this child's earlier pending ones (the same
	// child scanning again), before the cap counts them.
	var superseded []string
	if status == StatusPending {
		superseded, err = supersedePending(r.Context(), tx, pcID, sid, "", now)
		if err != nil {
			fail(w)
			return
		}
	}
	var n int
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM devices WHERE pc_id=? AND child_sid=? AND kind='phone' AND status IN ('active','pending')`,
		pcID, sid).Scan(&n); err != nil {
		fail(w)
		return
	}
	if n >= s.d.Limits.DevicesPerChild {
		// Rolled back: the token is not spent by a refused link.
		writeJSON(w, http.StatusConflict, map[string]string{"code": CodeDeviceCap})
		return
	}
	key := store.Token(32)
	id := store.Token(12)
	var personID sql.NullInt64
	_ = tx.QueryRowContext(r.Context(), `SELECT id FROM chat_person WHERE role='child' AND ref=? AND disabled_at IS NULL`, sid).Scan(&personID)
	var personVal any
	if personID.Valid {
		personVal = personID.Int64
	}
	name := cleanDeviceName(b.DeviceName, r.UserAgent())
	if _, err := tx.ExecContext(r.Context(), `INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, last_seen_at, kind, person_id)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, id, pcID, sid, store.Hash(key), name, status, now, now, KindPhone, personVal); err != nil {
		fail(w)
		return
	}
	var childName string
	_ = tx.QueryRowContext(r.Context(), `SELECT name FROM children WHERE pc_id=? AND sid=?`, pcID, sid).Scan(&childName)
	if err := tx.Commit(); err != nil {
		fail(w)
		return
	}
	s.audit("link", "device.linked", id)
	s.setCookie(w, key)
	s.notify("device.linked", map[string]any{"childSid": sid, "childName": childName, "deviceId": id, "deviceName": name, "pending": status == StatusPending})
	s.afterSuperseded(r.Context(), sid, superseded)
	if status == StatusPending && s.OnPending != nil {
		s.OnPending(r.Context(), PendingEvent{
			DeviceID: id, PCID: pcID, ChildSid: sid, ChildName: childName,
			DeviceName: name, OldDeviceName: oldDeviceName, PersonID: personID.Int64,
			ReplacesOld: activePhoneCount > 0, CreatedAt: now,
		})
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status, "childName": childName})
}

// handleLinkStatus tells a phone what became of its link request. The device
// cookie is the only input; no cookie or an unknown or revoked one is "unlinked".
func (s *Service) handleLinkStatus(w http.ResponseWriter, r *http.Request) {
	unlinked := map[string]any{"status": "unlinked"}
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		writeJSON(w, http.StatusOK, unlinked)
		return
	}
	var id, status, sid, pcID, kind string
	var created int64
	var reason sql.NullString
	err = s.d.DB.QueryRowContext(r.Context(), `SELECT device_id, status, child_sid, pc_id, created_at, decline_reason, kind FROM devices WHERE key_hash=?`,
		store.Hash(c.Value)).Scan(&id, &status, &sid, &pcID, &created, &reason, &kind)
	if err != nil || kind != KindPhone {
		writeJSON(w, http.StatusOK, unlinked)
		return
	}
	if status == StatusPending && s.now().Unix()-created >= int64(PendingDeviceTTL/time.Second) {
		s.expirePending(r.Context(), id)
		status = StatusExpired
	}
	switch status {
	case StatusPending, StatusDeclined, StatusExpired, StatusSuperseded:
		var childName string
		_ = s.d.DB.QueryRowContext(r.Context(), `SELECT name FROM children WHERE pc_id=? AND sid=?`, pcID, sid).Scan(&childName)
		out := map[string]any{"status": status, "childName": childName, "createdAt": created}
		if status == StatusDeclined && reason.Valid && reason.String != "" {
			out["reason"] = reason.String
		}
		writeJSON(w, http.StatusOK, out)
	case StatusActive:
		if _, _, ok := s.Identify(nil, r); ok {
			writeJSON(w, http.StatusOK, map[string]any{"status": StatusActive})
			return
		}
		writeJSON(w, http.StatusOK, unlinked)
	default:
		writeJSON(w, http.StatusOK, unlinked)
	}
}

// handleLinkReset is the phone's "Coba lagi": it drops the cookie of a device
// whose request ended (declined, expired, superseded). The cookie is HttpOnly,
// so the page cannot do it itself. A pending or linked device is left alone.
func (s *Service) handleLinkReset(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"code": "forbidden"})
		return
	}
	cleared := false
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		var status string
		err := s.d.DB.QueryRowContext(r.Context(), `SELECT status FROM devices WHERE key_hash=?`, store.Hash(c.Value)).Scan(&status)
		if err != nil || status == StatusDeclined || status == StatusExpired || status == StatusSuperseded || status == StatusRevoked {
			s.clearCookie(w)
			cleared = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "cleared": cleared})
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	list, err := s.List(r.Context(), "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Service) handleRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"code": "forbidden"})
		return
	}
	var a idArgs
	if !readBody(w, r, &a) || a.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": CodeBadArgs})
		return
	}
	if err := s.Revoke(r.Context(), a.ID); err != nil {
		var e *Error
		if errors.As(err, &e) && e.Code == CodeNotFound {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": CodeNotFound})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// serveUnlinked sends a visitor who is already linked (or an admin) back to
// "/", which routes them to their own page, instead of showing the link
// scanner again.
func (s *Service) serveUnlinked(w http.ResponseWriter, r *http.Request) {
	if id := s.Compose(r); id.Role == "admin" || (id.Role == "child" && id.ChildSid != "") {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.servePage("unlinked.html")(w, r)
}
