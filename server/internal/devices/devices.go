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
)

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

// Service is the linking and device logic.
type Service struct {
	d         app.Deps
	redeemLim *ratelimit.Limiter // 5 redeems per 10 minutes per IP
	peekLim   *ratelimit.Limiter

	codeMu    sync.Mutex
	codeFails map[string][]time.Time // failed code lookups per IP, within codeFailWindow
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
	now := s.now().Unix()
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if a.ChildName != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO children(pc_id, sid, name) VALUES(?,?,?)
			ON CONFLICT(pc_id, sid) DO UPDATE SET name=excluded.name`, pcID, a.ChildSid, a.ChildName); err != nil {
			return nil, err
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE pc_id=? AND child_sid=? AND status IN ('active','pending')`,
		pcID, a.ChildSid).Scan(&n); err != nil {
		return nil, err
	}
	if n >= s.d.Limits.DevicesPerChild {
		return nil, &Error{CodeDeviceCap}
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM link_tokens WHERE pc_id=? AND child_sid=? AND created_at>?`,
		pcID, a.ChildSid, now-3600).Scan(&n); err != nil {
		return nil, err
	}
	if n >= s.d.Limits.LinkTokensPerHr {
		return nil, &Error{CodeLinkRate}
	}
	// A new token replaces any older open one for this child.
	if _, err := tx.ExecContext(ctx, `UPDATE link_tokens SET used_at=? WHERE pc_id=? AND child_sid=? AND used_at IS NULL`,
		now, pcID, a.ChildSid); err != nil {
		return nil, err
	}
	tok := newLinkToken()
	exp := now + int64(s.d.Limits.LinkToken/time.Second)
	// Unique among live tokens, so a code names exactly one of them.
	var code, codeHash string
	for i := 0; ; i++ {
		if i == 50 {
			return nil, &Error{CodeLinkRate}
		}
		code = newLinkCode()
		codeHash = store.Hash(code)
		var live int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM link_tokens WHERE code_hash=? AND used_at IS NULL AND expires_at>?`,
			codeHash, now).Scan(&live); err != nil {
			return nil, err
		}
		if live == 0 {
			break
		}
	}
	appr := 0
	if a.RequireApproval {
		appr = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO link_tokens(token_hash, pc_id, child_sid, created_at, expires_at, require_approval, code_hash)
		VALUES(?,?,?,?,?,?,?)`, store.Hash(tok), pcID, a.ChildSid, now, exp, appr, codeHash); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return LinkCreateResult{URL: s.d.Cfg.Origin + "/link#" + tok, Code: code, ExpiresAt: exp}, nil
}

// DeviceInfo is one entry of devices.list.
type DeviceInfo struct {
	ID         string `json:"id"`
	ChildSid   string `json:"childSid"`
	ChildName  string `json:"childName"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	CreatedAt  int64  `json:"createdAt"`
	LastSeenAt *int64 `json:"lastSeenAt"`
	Revoked    bool   `json:"revoked"`
}

// List returns devices, newest first; pcID "" means every PC.
func (s *Service) List(ctx context.Context, pcID string) ([]DeviceInfo, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT d.device_id, d.child_sid, COALESCE(c.name,''), d.name, d.status, d.created_at, d.last_seen_at
		FROM devices d LEFT JOIN children c ON c.pc_id=d.pc_id AND c.sid=d.child_sid
		WHERE (?1='' OR d.pc_id=?1) ORDER BY d.created_at DESC, d.device_id`, pcID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceInfo{}
	for rows.Next() {
		var di DeviceInfo
		var seen sql.NullInt64
		if err := rows.Scan(&di.ID, &di.ChildSid, &di.ChildName, &di.Name, &di.Status, &di.CreatedAt, &seen); err != nil {
			return nil, err
		}
		if seen.Valid {
			v := seen.Int64
			di.LastSeenAt = &v
		}
		di.Revoked = di.Status == StatusRevoked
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
	res, err := s.d.DB.ExecContext(ctx, `UPDATE devices SET status='active' WHERE device_id=? AND status='pending'`, a.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, &Error{CodeNotFound}
	}
	s.audit("devices", "device.approved", a.ID)
	return map[string]bool{"ok": true}, nil
}

// Revoke ends a device at once. It works with the PC off; the PC is told
// afterwards on a best effort basis.
func (s *Service) Revoke(ctx context.Context, id string) error {
	var pcID, sid, name string
	err := s.d.DB.QueryRowContext(ctx, `UPDATE devices SET status='revoked', revoked_at=? WHERE device_id=? AND status!='revoked'
		RETURNING pc_id, child_sid, name`, s.now().Unix(), id).Scan(&pcID, &sid, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return &Error{CodeNotFound}
	}
	if err != nil {
		return err
	}
	s.audit("devices", "device.revoked", id)
	s.notify("device.revoked", map[string]string{"childSid": sid, "deviceId": id, "deviceName": name})
	return nil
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
	var status string
	var created int64
	var seen sql.NullInt64
	err = s.d.DB.QueryRowContext(r.Context(), `SELECT device_id, child_sid, status, created_at, last_seen_at FROM devices WHERE key_hash=?`,
		store.Hash(c.Value)).Scan(&deviceID, &childSid, &status, &created, &seen)
	if err != nil {
		s.clearCookie(w)
		return "", "", false
	}
	switch status {
	case StatusPending:
		return "", "", false
	case StatusActive:
	default:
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
		s.setCookie(w, c.Value)
	}
	return childSid, deviceID, true
}

func (s *Service) setCookie(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: value, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(s.d.Limits.DeviceCookie / time.Second)})
}

func (s *Service) clearCookie(w http.ResponseWriter) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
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
	var n int
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM devices WHERE pc_id=? AND child_sid=? AND status IN ('active','pending')`,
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
	status := StatusActive
	if approval == 1 {
		status = StatusPending
	}
	name := cleanDeviceName(b.DeviceName, r.UserAgent())
	if _, err := tx.ExecContext(r.Context(), `INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, last_seen_at)
		VALUES(?,?,?,?,?,?,?,?)`, id, pcID, sid, store.Hash(key), name, status, now, now); err != nil {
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
	writeJSON(w, http.StatusOK, map[string]string{"status": status, "childName": childName})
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
