package tunnel

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

// allowed is the tunnel allow-list (both sides). Prefix entries end in "/" and
// match on that boundary; the others match the path or the path plus "/...".
// /api/agent/ is deliberately absent and can never be added by a prefix.
var allowedExact = []string{"/admin", "/request", "/api/request", "/api/turn"}
var allowedPrefix = []string{"/api/admin/", "/assets/"}

// Allowed reports whether path may be forwarded to the PC.
func Allowed(path string) bool {
	if !cleanPath(path) {
		return false
	}
	if path == "/" {
		return true
	}
	for _, e := range allowedExact {
		if path == e || strings.HasPrefix(path, e+"/") {
			return true
		}
	}
	for _, p := range allowedPrefix {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// cleanPath rejects dot segments, empty segments, backslashes and control
// characters in the decoded path, so no encoding trick can walk out of a prefix.
func cleanPath(p string) bool {
	if p == "" || p[0] != '/' || strings.ContainsRune(p, '\\') {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	segs := strings.Split(p[1:], "/")
	for i, s := range segs {
		if s == "." || s == ".." {
			return false
		}
		if s == "" && i != len(segs)-1 { // "//" inside the path
			return false
		}
	}
	return true
}

type routeKind int

const (
	routePublic routeKind = iota // "/" and /assets/: anon identity forwarded
	routeAdmin                   // /admin, /api/admin/: admin session only
	routeChild                   // /request, /api/request, /api/turn: linked child device only
)

func kindOf(path string) routeKind {
	switch {
	case path == "/" || strings.HasPrefix(path, "/assets/"):
		return routePublic
	case path == "/admin" || strings.HasPrefix(path, "/admin/") || strings.HasPrefix(path, "/api/admin/"):
		return routeAdmin
	}
	return routeChild
}

func isAPI(path string) bool { return strings.HasPrefix(path, "/api/") }

func isUnsafe(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

func (s *Server) proxy(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if !Allowed(path) {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if isUnsafe(r.Method) && !s.checkOrigin(r) {
		jsonErr(w, http.StatusForbidden, "csrf")
		return
	}

	// "/" is never forwarded: the VPS decides where each visitor goes. (Forwarding it let the PC's own
	// redirect answer for a visitor the VPS had not checked.)
	if path == "/" {
		if isUnsafe(r.Method) {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// The app (/chat) is the home of an admin and of a linked child, whatever the chat switch says:
		// with chat off the app just hides its Chat tab.
		to := "/v/unlinked.html"
		switch id := identify(r); {
		case id.Role == RoleAdmin, id.Role == RoleChild && id.ChildSid != "":
			to = chatTarget(r, "/chat")
		}
		redirect(w, r, to)
		return
	}

	kind := kindOf(path)
	id := app.Identity{Role: RoleAnon}
	switch kind {
	case routeAdmin:
		id = identify(r)
		if id.Role != RoleAdmin {
			if isAPI(path) {
				jsonErr(w, http.StatusUnauthorized, "unauthorized")
			} else {
				redirect(w, r, "/v/login.html?next="+url.QueryEscape(r.URL.RequestURI()))
			}
			return
		}
		id = app.Identity{Role: RoleAdmin}
	case routeChild:
		id = identify(r)
		switch id.Role {
		case RoleAdmin:
			// The child portal (and its picker) is for a linked phone only. An admin has the dashboard,
			// which has its own APIs.
			if isAPI(path) {
				jsonErr(w, http.StatusForbidden, "admin_not_child")
			} else {
				redirect(w, r, "/admin")
			}
			return
		case RoleChild:
			if id.ChildSid == "" {
				id = app.Identity{Role: RoleAnon}
			}
		default:
			id = app.Identity{Role: RoleAnon}
		}
		if id.Role == RoleAnon {
			if isAPI(path) {
				jsonErr(w, http.StatusUnauthorized, "unlinked")
			} else {
				redirect(w, r, "/v/unlinked.html")
			}
			return
		}
		// The request page is the app's Waktu tab. Its API routes keep forwarding
		// (the Waktu tab and the offline queue use them).
		if path == "/request" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			redirect(w, r, "/chat#/fam")
			return
		}
	}

	if !s.Online() {
		if kind != routePublic && OfflineHook != nil && OfflineHook(w, r, id) {
			return
		}
		s.offline(w, r, kind, path)
		return
	}

	var body []byte
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		lim := int64(s.d.Limits.MaxRequestBody)
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, lim))
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				jsonErr(w, http.StatusRequestEntityTooLarge, "too_large")
			} else {
				jsonErr(w, http.StatusBadRequest, "bad_body")
			}
			return
		}
		body = b
	}

	// Only these three request headers are ever copied. Cookie, Authorization
	// and every X-PC-* header die here by construction.
	hdr := map[string]string{}
	for k := range forwardReqHeaders {
		if v := r.Header.Get(k); v != "" {
			hdr[k] = v
		}
	}
	res, err := s.Forward(r.Context(), app.Req{
		Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.RawQuery, Headers: hdr, Body: body, Identity: id,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrOffline):
			s.offline(w, r, kind, path)
		case errors.Is(err, ErrTimeout):
			jsonErr(w, http.StatusGatewayTimeout, "pc_timeout")
		case errors.Is(err, ErrTooLarge):
			jsonErr(w, http.StatusRequestEntityTooLarge, "too_large")
		default:
			jsonErr(w, http.StatusBadGateway, "bad_gateway")
		}
		return
	}
	h := w.Header()
	for k, v := range res.Headers {
		h.Set(k, v)
	}
	if h.Get("Cache-Control") == "" && kind != routePublic {
		h.Set("Cache-Control", "no-store")
	}
	w.WriteHeader(res.Status)
	if r.Method != http.MethodHead {
		w.Write(res.Body)
	}
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, to, http.StatusFound)
}

// offline answers when the PC is off and nothing else claimed the request.
func (s *Server) offline(w http.ResponseWriter, r *http.Request, kind routeKind, path string) {
	switch {
	case kind == routePublic:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("pc offline\n"))
	case isAPI(path):
		code := "pc_offline"
		if strings.HasPrefix(path, "/api/turn") {
			code = "turn.pc_off"
		}
		jsonErr(w, http.StatusServiceUnavailable, code)
	default:
		redirect(w, r, offlineTarget(path))
	}
}

// offlineTarget is the offline page, remembering where the visitor was going so the
// page can send them back once the PC is on. Only /admin and /request (and below) are kept.
func offlineTarget(path string) string {
	for _, p := range []string{"/admin", "/request"} {
		if path == p || strings.HasPrefix(path, p+"/") {
			return "/v/offline.html?next=" + url.QueryEscape(path)
		}
	}
	return "/v/offline.html"
}

// handleOnline lets the offline page ask whether the PC is connected. No secrets: one boolean.
func (s *Server) handleOnline(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]bool{"online": s.Online()})
}
