package tunnel

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/ratelimit"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/web"
)

// DefaultForwardTimeout is how long Forward waits for the PC's res.
const DefaultForwardTimeout = 25 * time.Second

// Server is the live tunnel: at most one PC connection at a time.
type Server struct {
	d       app.Deps
	timeout time.Duration
	limit   *ratelimit.Limiter // per-IP: failed or bursty tunnel/pair attempts

	mu  sync.Mutex
	cur *peer
	wg  sync.WaitGroup // tunnel handlers and their call goroutines

	queue *OfflineQueue
}

// peer is one accepted WebSocket.
type peer struct {
	ws       *websocket.Conn
	pcID     string
	lastPong atomic.Int64 // unix nanoseconds
	done     chan struct{}
	once     sync.Once

	mu    sync.Mutex
	reqs  map[string]chan Res
	calls map[string]chan Reply
}

func newServer(d app.Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Limits.MaxBodyBytes == 0 {
		d.Limits = app.DefaultLimits()
	}
	return &Server{d: d, timeout: DefaultForwardTimeout, limit: ratelimit.New(ratelimit.PerMinute(30), 10), queue: newQueue(d)}
}

func (s *Server) mount(mux *http.ServeMux) {
	path := s.d.Cfg.TunnelPath
	if path == "" {
		path = config.DefaultTunnelPath
	}
	mux.HandleFunc("GET "+path, s.handleTunnel)
	mux.HandleFunc("POST /api/pc/pair", s.handlePair)
	mux.HandleFunc("POST /api/pc/enroll", s.handleEnroll)
	mux.HandleFunc("GET /v/offline.html", s.adminOnly(web.Page("offline.html")))
	mux.HandleFunc("GET /api/vps/online", s.handleOnline)
	mux.HandleFunc("GET /api/vps/offline", s.adminOnly(s.handleOffline))
	mux.Handle("/", http.HandlerFunc(s.proxy))
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// authPC resolves the bearer pc_secret to a pc_id. Only the hash is compared.
func (s *Server) authPC(r *http.Request) (string, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" || len(tok) > 256 {
		return "", false
	}
	want := store.Hash(tok)
	var id, got string
	err := s.d.DB.QueryRow(`SELECT pc_id, secret_hash FROM pcs WHERE secret_hash = ? AND revoked_at IS NULL`, want).Scan(&id, &got)
	if err != nil {
		return "", false
	}
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	if subtle.ConstantTimeCompare(a[:], b[:]) != 1 {
		return "", false
	}
	return id, true
}

func jsonErr(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"code": code})
}

func (s *Server) handleTunnel(w http.ResponseWriter, r *http.Request) {
	if ok, _ := s.limit.Allow("t:" + clientIP(r)); !ok {
		jsonErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	pcID, ok := s.authPC(r)
	if !ok {
		jsonErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s.wg.Add(1)
	defer s.wg.Done()
	ws.SetReadLimit(int64(s.d.Limits.MaxMessageBytes))
	p := &peer{ws: ws, pcID: pcID, done: make(chan struct{}), reqs: map[string]chan Res{}, calls: map[string]chan Reply{}}
	p.lastPong.Store(s.d.Now().UnixNano())

	s.mu.Lock()
	old := s.cur
	s.cur = p
	s.mu.Unlock()
	if old != nil {
		go old.close(websocket.StatusCode(CloseReplaced), "replaced")
	}
	s.d.DB.Exec(`UPDATE pcs SET last_seen_at = ? WHERE pc_id = ?`, s.d.Now().Unix(), pcID)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.pingLoop(ctx, p)
	s.readLoop(ctx, p)

	p.finish()
	s.mu.Lock()
	gone := s.cur == p
	if gone {
		s.cur = nil
	}
	s.mu.Unlock()
	s.d.DB.Exec(`UPDATE pcs SET last_seen_at = ? WHERE pc_id = ?`, s.d.Now().Unix(), pcID)
	if gone && OnGone != nil {
		OnGone(pcID)
	}
}

func (p *peer) close(code websocket.StatusCode, reason string) {
	p.finish() // wake waiters first: Close can wait for the peer's close frame
	p.ws.Close(code, reason)
}

// finish wakes every waiter; they see done and fail with ErrOffline.
func (p *peer) finish() { p.once.Do(func() { close(p.done) }) }

func (p *peer) send(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return p.ws.Write(ctx, websocket.MessageText, b)
}

// pingLoop pings every TunnelPing and drops the tunnel when no pong arrives
// within TunnelDead. A pong only arrives while readLoop is reading.
func (s *Server) pingLoop(ctx context.Context, p *peer) {
	t := time.NewTicker(s.d.Limits.TunnelPing)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.done:
			return
		case <-t.C:
		}
		pctx, cancel := context.WithTimeout(ctx, s.d.Limits.TunnelDead)
		err := p.ws.Ping(pctx)
		cancel()
		if err != nil {
			p.close(websocket.StatusGoingAway, "ping timeout")
			return
		}
		p.lastPong.Store(s.d.Now().UnixNano())
	}
}

// Online is true only while a tunnel is live and a pong came recently.
func (s *Server) Online() bool {
	s.mu.Lock()
	p := s.cur
	s.mu.Unlock()
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
	}
	return s.d.Now().Sub(time.Unix(0, p.lastPong.Load())) <= s.d.Limits.TunnelDead
}

func (s *Server) current() (*peer, error) {
	if !s.Online() {
		return nil, ErrOffline
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return nil, ErrOffline
	}
	return s.cur, nil
}

func (s *Server) readLoop(ctx context.Context, p *peer) {
	for {
		typ, data, err := p.ws.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			p.ws.Close(websocket.StatusUnsupportedData, "text only")
			return
		}
		var head struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(data, &head) != nil {
			p.ws.Close(websocket.StatusProtocolError, "bad json")
			return
		}
		switch head.Type {
		case TypePing:
			p.send(ctx, map[string]string{"type": TypePong})
		case TypeHello:
			var h Hello
			if json.Unmarshal(data, &h) != nil || h.V != Version {
				p.ws.Close(websocket.StatusProtocolError, "unsupported protocol version")
				return
			}
			s.onHello(ctx, p, h)
		case TypeRes:
			var m Res
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			p.mu.Lock()
			ch := p.reqs[m.ID]
			delete(p.reqs, m.ID)
			p.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case TypeReply:
			var m Reply
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			p.mu.Lock()
			ch := p.calls[m.ID]
			delete(p.calls, m.ID)
			p.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case TypeCall:
			var m Call
			if json.Unmarshal(data, &m) == nil {
				s.wg.Add(1)
				go func() { defer s.wg.Done(); s.onCall(ctx, p, m) }()
			}
		case TypeAck:
			var m Ack
			if json.Unmarshal(data, &m) == nil && OnAck != nil {
				OnAck(ctx, p.pcID, m)
			}
		}
	}
}

const maxChildren = 64

func (s *Server) onHello(ctx context.Context, p *peer, h Hello) {
	if len(h.Children) > maxChildren {
		h.Children = h.Children[:maxChildren]
	}
	if tx, err := s.d.DB.Begin(); err == nil {
		tx.Exec(`DELETE FROM children WHERE pc_id = ?`, p.pcID)
		for _, c := range h.Children {
			if c.Sid == "" || len(c.Sid) > 128 {
				continue
			}
			name := c.Name
			if len(name) > 100 {
				name = name[:100]
			}
			tx.Exec(`INSERT OR REPLACE INTO children(pc_id, sid, name) VALUES(?,?,?)`, p.pcID, c.Sid, name)
		}
		tx.Commit()
	}
	var queued int
	s.d.DB.QueryRow(`SELECT COUNT(*) FROM queue WHERE pc_id = ? AND status = 'queued'`, p.pcID).Scan(&queued)
	w := Welcome{Type: TypeWelcome, V: Version, ServerTime: s.d.Now().Unix(), Queued: queued}
	if p.send(ctx, w) != nil {
		return
	}
	if OnHello != nil {
		OnHello(ctx, p.pcID, func(v any) error { return p.send(ctx, v) })
	}
}

func (s *Server) onCall(ctx context.Context, p *peer, c Call) {
	rep := Reply{Type: TypeReply, ID: c.ID}
	h := opFor(c.Op)
	if h == nil {
		rep.Error = "unsupported_op"
	} else if data, err := h(ctx, p.pcID, c.Args); err != nil {
		rep.Error = err.Error()
	} else if raw, err := json.Marshal(data); err != nil {
		rep.Error = "encode"
	} else {
		rep.OK, rep.Data = true, raw
	}
	p.send(ctx, rep)
}

// Forward replays one HTTP request on the PC and waits for its res.
func (s *Server) Forward(ctx context.Context, r app.Req) (app.Res, error) {
	if len(r.Body) > s.d.Limits.MaxBodyBytes {
		return app.Res{}, ErrTooLarge
	}
	p, err := s.current()
	if err != nil {
		return app.Res{}, err
	}
	id := "r-" + store.Token(12)
	ch := make(chan Res, 1)
	p.mu.Lock()
	p.reqs[id] = ch
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.reqs, id); p.mu.Unlock() }()

	hdr := map[string]string{}
	for k, v := range r.Headers {
		if k = strings.ToLower(k); forwardReqHeaders[k] {
			hdr[k] = v
		}
	}
	msg := Req{Type: TypeReq, ID: id, Method: r.Method, Path: r.Path, Query: r.Query, Headers: hdr, Body: r.Body, Identity: r.Identity}
	if err := p.send(ctx, msg); err != nil {
		return app.Res{}, ErrOffline
	}
	t := time.NewTimer(s.timeout)
	defer t.Stop()
	select {
	case res := <-ch:
		if len(res.Body) > s.d.Limits.MaxBodyBytes || res.Status < 100 || res.Status > 599 {
			return app.Res{}, ErrBadRes
		}
		out := app.Res{Status: res.Status, Body: res.Body, Headers: map[string]string{}}
		for k, v := range res.Headers {
			if k = strings.ToLower(k); forwardResHeaders[k] && !strings.ContainsAny(v, "\r\n") {
				out.Headers[k] = v
			}
		}
		return out, nil
	case <-p.done:
		return app.Res{}, ErrOffline
	case <-t.C:
		return app.Res{}, ErrTimeout
	case <-ctx.Done():
		return app.Res{}, ctx.Err()
	}
}

var (
	forwardReqHeaders = map[string]bool{"content-type": true, "accept-language": true, "if-none-match": true}
	forwardResHeaders = map[string]bool{"content-type": true, "cache-control": true, "etag": true, "location": true}
)

// Call is an RPC to the PC that waits for the reply.
func (s *Server) Call(ctx context.Context, op string, args any) (json.RawMessage, error) {
	p, err := s.current()
	if err != nil {
		return nil, err
	}
	id := "c-" + store.Token(12)
	ch := make(chan Reply, 1)
	p.mu.Lock()
	p.calls[id] = ch
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.calls, id); p.mu.Unlock() }()
	if err := s.sendCall(ctx, p, id, op, args); err != nil {
		return nil, err
	}
	t := time.NewTimer(s.timeout)
	defer t.Stop()
	select {
	case rep := <-ch:
		if !rep.OK {
			return nil, errors.New(rep.Error)
		}
		return rep.Data, nil
	case <-p.done:
		return nil, ErrOffline
	case <-t.C:
		return nil, ErrTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Notify sends an RPC and does not wait for the answer.
func (s *Server) Notify(ctx context.Context, op string, args any) error {
	p, err := s.current()
	if err != nil {
		return err
	}
	return s.sendCall(ctx, p, "n-"+store.Token(12), op, args)
}

func (s *Server) sendCall(ctx context.Context, p *peer, id, op string, args any) error {
	raw := json.RawMessage(`{}`)
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return err
		}
		raw = b
	}
	if p.send(ctx, Call{Type: TypeCall, ID: id, Op: op, Args: raw}) != nil {
		return ErrOffline
	}
	return nil
}

// dropPC closes the live tunnel when it belongs to pcID (secret replaced).
// shutdown closes the live tunnel and waits until its handler and call
// goroutines have returned, so nothing reads the package hooks afterwards.
func (s *Server) shutdown() {
	s.mu.Lock()
	p := s.cur
	s.mu.Unlock()
	if p != nil {
		p.finish()
		p.ws.CloseNow()
	}
	s.wg.Wait()
}

func (s *Server) dropPC(pcID string) {
	s.mu.Lock()
	p := s.cur
	s.mu.Unlock()
	if p != nil && p.pcID == pcID {
		go p.close(websocket.StatusPolicyViolation, "secret replaced")
	}
}

