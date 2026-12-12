// Package auth holds passkey login, admin sessions, the CSRF origin check and
// enrolment tokens (spec sections 2 and 3).
package auth

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/ratelimit"
	"github.com/darktama/parentalcontrol/server/internal/web"
)

const (
	challengeLife = 5 * time.Minute
	maxChallenges = 256
	maxBody       = 64 << 10
)

// Service is the state behind the routes: the WebAuthn relying party and the
// in-memory, single-use challenges.
type Service struct {
	d  app.Deps
	wa *webauthn.WebAuthn

	mu         sync.Mutex
	challenges map[string]challenge

	failMu sync.Mutex
	fails  map[string]*failState
}

type challenge struct {
	session   webauthn.SessionData
	kind      string // "login" | "enroll"
	tokenHash string
	expires   time.Time
}

// New builds the service. Tests use it directly; Register wraps it.
func New(d app.Deps) (*Service, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          d.Cfg.Domain,
		RPDisplayName: "Parental Control",
		RPOrigins:     []string{d.Cfg.Origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
	})
	if err != nil {
		return nil, err
	}
	return &Service{d: d, wa: wa, challenges: map[string]challenge{}, fails: map[string]*failState{}}, nil
}

// credParams are the algorithms we accept: ES256 and RS256 (spec section 2).
var credParams = []protocol.CredentialParameter{
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgRS256},
}

// Register mounts the auth routes and the /v/* pages. It panics only when the
// configuration cannot form a WebAuthn relying party, which main reports at start.
func Register(mux *http.ServeMux, d app.Deps) {
	s, err := New(d)
	if err != nil {
		if d.Log != nil {
			d.Log.Error("passkey configuration", "err", err)
		}
		return
	}
	s.Mount(mux)
}

// Mount registers every route on mux.
func (s *Service) Mount(mux *http.ServeMux) {
	s.wireTunnel()
	web.Mount(mux)
	mux.HandleFunc("GET /v/login.html", s.serveLogin)
	mux.HandleFunc("GET /enroll", web.Page("enroll.html"))

	lim := ratelimit.New(ratelimit.PerMinute(10), 10)
	guard := func(h http.HandlerFunc) http.Handler {
		return ratelimit.Middleware(lim, s.ClientIP)(CSRF(s.d.Cfg)(h))
	}
	mux.Handle("POST /auth/login/begin", guard(s.loginBegin))
	mux.Handle("POST /auth/login/finish", guard(s.loginFinish))
	mux.Handle("POST /auth/logout", guard(s.logout))
	mux.Handle("POST /auth/enroll/begin", guard(s.enrollBegin))
	mux.Handle("POST /auth/enroll/finish", guard(s.enrollFinish))
	mux.HandleFunc("GET /auth/session", s.session)
}

// ClientIP is the caller's address. In proxy mode cmd/pcserver's trustProxy has
// normally rewritten RemoteAddr already (PCS_TRUSTED_PROXIES); this is a second
// layer for a loopback peer.
func (s *Service) ClientIP(r *http.Request) string { return ClientIP(s.d.Cfg.TLSMode, r) }

// ClientIP returns the caller's address for rate limits and logs.
func ClientIP(tlsMode string, r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if tlsMode == "proxy" {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
				parts := strings.Split(xff, ",")
				if c := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(c) != nil {
					return c
				}
			}
		}
	}
	return host
}

// ipPrefix keeps /24 (IPv4) or /48 (IPv6) for the session record.
func ipPrefix(ip string) string {
	p := net.ParseIP(ip)
	if p == nil {
		return ""
	}
	if v4 := p.To4(); v4 != nil {
		return v4.Mask(net.CIDRMask(24, 32)).String() + "/24"
	}
	return p.Mask(net.CIDRMask(48, 128)).String() + "/48"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid")
		return false
	}
	return true
}

// ---- challenges ----

func (s *Service) putChallenge(c challenge) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.d.Now()
	for k, v := range s.challenges {
		if now.After(v.expires) {
			delete(s.challenges, k)
		}
	}
	if len(s.challenges) >= maxChallenges { // flood: drop the oldest-expiring
		var oldest string
		var ot time.Time
		for k, v := range s.challenges {
			if oldest == "" || v.expires.Before(ot) {
				oldest, ot = k, v.expires
			}
		}
		delete(s.challenges, oldest)
	}
	c.expires = now.Add(challengeLife)
	s.challenges[c.session.Challenge] = c
}

// takeChallenge removes and returns the challenge: single use, 5 minutes.
func (s *Service) takeChallenge(key, kind string) (challenge, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.challenges[key]
	if !ok {
		return challenge{}, false
	}
	delete(s.challenges, key)
	if c.kind != kind || s.d.Now().After(c.expires) {
		return challenge{}, false
	}
	return c, true
}

// ---- login failure back-off (five in a row from one IP double the wait) ----

type failState struct {
	n    int
	last time.Time
}

func (s *Service) failWait(ip string) time.Duration {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	f := s.fails[ip]
	if f == nil || f.n < 5 {
		return 0
	}
	wait := 5 * time.Second << min(f.n-5, 8)
	if wait > 15*time.Minute {
		wait = 15 * time.Minute
	}
	if left := wait - s.d.Now().Sub(f.last); left > 0 {
		return left
	}
	return 0
}

func (s *Service) noteFail(ip string) {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	f := s.fails[ip]
	if f == nil {
		f = &failState{}
		s.fails[ip] = f
	}
	f.n++
	f.last = s.d.Now()
}

func (s *Service) clearFail(ip string) {
	s.failMu.Lock()
	delete(s.fails, ip)
	s.failMu.Unlock()
}
