package chat

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/darktama/parentalcontrol/server/internal/ratelimit"
)

const (
	wsSendBufSize       = 64
	wsUpgradesPerMinute = 10
	wsWriteTimeout      = 10 * time.Second
)

var hubs sync.Map // *Core -> *Hub

func init() {
	addRoutes(func(mux *http.ServeMux, c *Core) {
		h := c.Hub()
		mux.HandleFunc("GET /ws/chat", h.handleWS)
	})
}

// Hub manages active chat WebSocket connections, presence, and fan-out.
type Hub struct {
	core       *Core
	upgradeLim *ratelimit.Limiter
	wg         sync.WaitGroup

	mu        sync.RWMutex
	pending   int
	conns     map[*client]struct{}
	byPerson  map[int64]map[*client]struct{}
	byCred    map[string]map[*client]struct{}
	readyMeta func(Principal) map[string]any
}

// Hub returns the WebSocket hub for this Core, creating it and wiring its
// message, read, and credential hooks on the first call.
func (c *Core) Hub() *Hub {
	if v, ok := hubs.Load(c); ok {
		return v.(*Hub)
	}
	h := &Hub{
		core:       c,
		upgradeLim: ratelimit.New(ratelimit.PerMinute(wsUpgradesPerMinute), wsUpgradesPerMinute),
		conns:      map[*client]struct{}{},
		byPerson:   map[int64]map[*client]struct{}{},
		byCred:     map[string]map[*client]struct{}{},
	}
	if v, loaded := hubs.LoadOrStore(c, h); loaded {
		return v.(*Hub)
	}
	c.env.OnMessage = append(c.env.OnMessage, h.onMessage)
	c.env.OnRead = append(c.env.OnRead, h.onRead)
	c.env.OnCredentialGone = append(c.env.OnCredentialGone, h.onCredentialGone)
	return h
}

// ReadyMeta is what the ready frame would carry for p besides the core's own keys.
func (h *Hub) ReadyMeta(p Principal) map[string]any {
	h.mu.RLock()
	fn := h.readyMeta
	h.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(p)
}

// SetReadyMeta registers an optional callback whose returned keys are merged
// into each client's initial ready frame.
func (h *Hub) SetReadyMeta(fn func(Principal) map[string]any) {
	h.mu.Lock()
	h.readyMeta = fn
	h.mu.Unlock()
}

// HasVisibleSocket implements Presence: true when personID has at least one
// live socket whose latest focus frame reported visible: true.
func (h *Hub) HasVisibleSocket(personID int64) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for cl := range h.byPerson[personID] {
		select {
		case <-cl.done:
			continue
		default:
		}
		if cl.visible.Load() {
			return true
		}
	}
	return false
}

// Presence reports whether personID currently has a visible socket.
func (h *Hub) Presence(personID int64) bool {
	return h.HasVisibleSocket(personID)
}

// Broadcast delivers frame to every connected member of convID.
func (h *Hub) Broadcast(convID int64, frame any) {
	if convID <= 0 {
		return
	}
	data, err := marshalFrame(frame)
	if err != nil {
		return
	}
	rows, err := h.core.env.DB.Query(`SELECT m.person_id FROM chat_member m
		JOIN chat_person p ON p.id=m.person_id
		WHERE m.conv_id=? AND p.disabled_at IS NULL`, convID)
	if err != nil {
		return
	}
	var people []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			people = append(people, id)
		}
	}
	rows.Close()
	if len(people) == 0 {
		return
	}
	targets := h.clientsForPeople(people)
	for _, cl := range targets {
		cl.pushBytes(data)
	}
}

// BroadcastAll delivers frame to every connected socket.
func (h *Hub) BroadcastAll(frame any) {
	data, err := marshalFrame(frame)
	if err != nil {
		return
	}
	h.mu.RLock()
	targets := make([]*client, 0, len(h.byPerson))
	for _, set := range h.byPerson {
		for cl := range set {
			targets = append(targets, cl)
		}
	}
	h.mu.RUnlock()
	for _, cl := range targets {
		cl.pushBytes(data)
	}
}

// ToPerson delivers frame to every connected socket of personID.
func (h *Hub) ToPerson(personID int64, frame any) {
	if personID <= 0 {
		return
	}
	data, err := marshalFrame(frame)
	if err != nil {
		return
	}
	targets := h.clientsForPeople([]int64{personID})
	for _, cl := range targets {
		cl.pushBytes(data)
	}
}

// Close disconnects every active socket and waits for their loops to exit.
func (h *Hub) Close() {
	h.mu.RLock()
	list := make([]*client, 0, len(h.conns))
	for cl := range h.conns {
		list = append(list, cl)
	}
	h.mu.RUnlock()
	for _, cl := range list {
		cl.closeNow()
	}
	h.wg.Wait()
}

func (h *Hub) now() time.Time {
	if h.core.env.Now != nil {
		return h.core.env.Now()
	}
	return time.Now()
}

func (h *Hub) maxSockets() int {
	if h.core.env.Limits.MaxSockets > 0 {
		return h.core.env.Limits.MaxSockets
	}
	return 50
}

func (h *Hub) reserveSlot() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.conns)+h.pending >= h.maxSockets() {
		return false
	}
	h.pending++
	return true
}

func (h *Hub) releaseSlot() {
	h.mu.Lock()
	if h.pending > 0 {
		h.pending--
	}
	h.mu.Unlock()
}

func (h *Hub) promoteClient(cl *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending > 0 {
		h.pending--
	}
	h.conns[cl] = struct{}{}
	pm := h.byPerson[cl.principal.PersonID]
	if pm == nil {
		pm = map[*client]struct{}{}
		h.byPerson[cl.principal.PersonID] = pm
	}
	pm[cl] = struct{}{}
	if cl.principal.CredentialID != "" {
		cm := h.byCred[cl.principal.CredentialID]
		if cm == nil {
			cm = map[*client]struct{}{}
			h.byCred[cl.principal.CredentialID] = cm
		}
		cm[cl] = struct{}{}
	}
}

func (h *Hub) removeClient(cl *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.conns[cl]; !ok {
		return
	}
	delete(h.conns, cl)
	if pm := h.byPerson[cl.principal.PersonID]; pm != nil {
		delete(pm, cl)
		if len(pm) == 0 {
			delete(h.byPerson, cl.principal.PersonID)
		}
	}
	if cl.principal.CredentialID != "" {
		if cm := h.byCred[cl.principal.CredentialID]; cm != nil {
			delete(cm, cl)
			if len(cm) == 0 {
				delete(h.byCred, cl.principal.CredentialID)
			}
		}
	}
}

func (h *Hub) clientsForPeople(people []int64) []*client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*client
	for _, id := range people {
		for cl := range h.byPerson[id] {
			out = append(out, cl)
		}
	}
	return out
}

func (h *Hub) onMessage(m Message) {
	rows, err := h.core.env.DB.Query(`SELECT m.person_id, m.since_msg_id FROM chat_member m
		JOIN chat_person p ON p.id=m.person_id
		WHERE m.conv_id=? AND p.disabled_at IS NULL`, m.ConvID)
	if err != nil {
		return
	}
	var people []int64
	for rows.Next() {
		var id, since int64
		if rows.Scan(&id, &since) == nil && m.ID > since {
			people = append(people, id)
		}
	}
	rows.Close()
	if len(people) == 0 {
		return
	}
	targets := h.clientsForPeople(people)
	if len(targets) == 0 {
		return
	}
	// Render per recipient so clientId stays sender-only and DeleteAware
	// original text stays restricted to allowed roles.
	type viewKey struct {
		person int64
		role   string
	}
	rendered := make(map[viewKey][]byte, len(people))
	for _, cl := range targets {
		k := viewKey{cl.principal.PersonID, cl.principal.Role}
		b, ok := rendered[k]
		if !ok {
			var err error
			b, err = json.Marshal(msgFrame{
				T:    frameMsg,
				Conv: m.ConvID,
				M:    h.core.View(cl.principal, m),
			})
			if err != nil {
				continue
			}
			rendered[k] = b
		}
		cl.pushBytes(b)
	}
}

func (h *Hub) onRead(personID, convID, upTo int64) {
	h.Broadcast(convID, readFrame{T: frameRead, Conv: convID, By: personID, UpTo: upTo})
}

func (h *Hub) onCredentialGone(credentialID string) {
	if credentialID == "" {
		return
	}
	h.mu.RLock()
	var list []*client
	for cl := range h.byCred[credentialID] {
		list = append(list, cl)
	}
	h.mu.RUnlock()
	for _, cl := range list {
		cl.closeNow()
	}
}

func (h *Hub) handleWS(w http.ResponseWriter, r *http.Request) {
	if h.core.off(w) {
		return
	}
	if r.Header.Get("Origin") == "" {
		fail(w, http.StatusForbidden, "origin")
		return
	}
	check := h.core.env.CheckOrigin
	if check == nil {
		check = sameOrigin
	}
	if !check(r) {
		fail(w, http.StatusForbidden, "origin")
		return
	}
	p, ok := h.core.env.Authenticate(r)
	if !ok || p.PersonID <= 0 {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var off int
	if err := h.core.env.DB.QueryRowContext(r.Context(), `SELECT disabled_at IS NOT NULL FROM chat_person WHERE id=?`, p.PersonID).Scan(&off); err != nil || off != 0 {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if ok, wait := h.upgradeLim.Allow(wsClientIP(r)); !ok {
		secs := int((wait + time.Second - 1) / time.Second)
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		fail(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if !h.reserveSlot() {
		fail(w, http.StatusServiceUnavailable, "too_many_sockets")
		return
	}
	reserved := true
	defer func() {
		if reserved {
			h.releaseSlot()
		}
	}()

	name, convs, status, code := h.core.loadMe(r.Context(), p)
	if code != "" {
		fail(w, status, code)
		return
	}
	h.mu.RLock()
	metaFn := h.readyMeta
	h.mu.RUnlock()
	var extra map[string]any
	if metaFn != nil {
		extra = metaFn(p)
	}
	readyBytes, err := marshalReady(readyFrame{
		T: frameReady, V: wsVersion,
		Me:         meView{PersonID: p.PersonID, Role: p.Role, Name: name, Method: p.Method},
		Convs:      convs,
		ServerTime: h.now().Unix(),
	}, extra)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}

	nowNano := h.now().UnixNano()
	cl := &client{
		hub:       h,
		ws:        ws,
		principal: p,
		sendCh:    make(chan []byte, wsSendBufSize),
		done:      make(chan struct{}),
	}
	cl.lastHeard.Store(nowNano)
	cl.lastPingSent.Store(nowNano)
	cl.sendCh <- readyBytes

	h.promoteClient(cl)
	reserved = false

	h.wg.Add(1)
	defer h.wg.Done()

	var connWG sync.WaitGroup
	connWG.Add(2)
	go func() { defer connWG.Done(); h.writeLoop(cl) }()
	go func() { defer connWG.Done(); h.pingLoop(cl) }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.readLoop(ctx, cl)
	cl.closeNow()
	connWG.Wait()
}

type client struct {
	hub          *Hub
	ws           *websocket.Conn
	principal    Principal
	sendCh       chan []byte
	done         chan struct{}
	closeOnce    sync.Once
	visible      atomic.Bool
	lastHeard    atomic.Int64
	lastPingSent atomic.Int64
}

func (cl *client) closeNow() {
	cl.closeOnce.Do(func() {
		close(cl.done)
		cl.hub.removeClient(cl)
		_ = cl.ws.CloseNow()
	})
}

func (cl *client) pushBytes(data []byte) bool {
	select {
	case <-cl.done:
		return false
	default:
	}
	select {
	case <-cl.done:
		return false
	case cl.sendCh <- data:
		return true
	default:
		// Slow client: drop so it reconnects and resyncs via REST.
		cl.closeNow()
		return false
	}
}

func (cl *client) sendAck(clientID string, id, createdAt int64) {
	b, err := json.Marshal(ackFrame{T: frameAck, ClientID: clientID, ID: id, CreatedAt: createdAt})
	if err == nil {
		cl.pushBytes(b)
	}
}

func (cl *client) sendAckErr(clientID, code string) {
	b, err := json.Marshal(ackFrame{T: frameAck, ClientID: clientID, Err: &ackErr{Code: code}})
	if err == nil {
		cl.pushBytes(b)
	}
}

func (h *Hub) readLoop(ctx context.Context, cl *client) {
	defer cl.closeNow()
	maxFrame := int64(h.core.env.Limits.WSFrameBytes)
	if maxFrame <= 0 {
		maxFrame = 64 << 10
	}
	cl.ws.SetReadLimit(maxFrame)
	for {
		typ, data, err := cl.ws.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			_ = cl.ws.Close(websocket.StatusUnsupportedData, "text only")
			return
		}
		cl.lastHeard.Store(h.now().UnixNano())
		if !h.handleFrame(ctx, cl, data) {
			return
		}
	}
}

func (h *Hub) handleFrame(ctx context.Context, cl *client, data []byte) bool {
	var head frameHead
	if json.Unmarshal(data, &head) != nil {
		_ = cl.ws.Close(websocket.StatusProtocolError, "bad json")
		return false
	}
	switch head.T {
	case framePing:
		cl.pushBytes(pongFrameBytes)
	case framePong:
	case frameFocus:
		var f focusFrame
		if json.Unmarshal(data, &f) == nil {
			cl.visible.Store(f.Visible)
		}
	case frameSend:
		var req sendReq
		if h.core.disabled() {
			json.Unmarshal(data, &req)
			cl.sendAckErr(req.ClientID, "chat_disabled")
			return true
		}
		if json.Unmarshal(data, &req) != nil {
			cl.sendAckErr("", "bad_request")
			return true
		}
		m, _, code, _ := h.core.sendMessage(ctx, cl.principal, req)
		if code != "" {
			cl.sendAckErr(req.ClientID, code)
			return true
		}
		cl.sendAck(m.ClientID, m.ID, m.CreatedAt)
	case frameRead:
		var req readReq
		if json.Unmarshal(data, &req) != nil {
			return true
		}
		_, _, _ = h.core.markRead(ctx, cl.principal, req.Conv, req.UpTo)
	default:
		// Reserved (call.*) and unknown frame types are ignored.
	}
	return true
}

func (h *Hub) writeLoop(cl *client) {
	defer cl.closeNow()
	for {
		select {
		case <-cl.done:
			return
		case data := <-cl.sendCh:
			ctx, cancel := context.WithTimeout(context.Background(), wsWriteTimeout)
			err := cl.ws.Write(ctx, websocket.MessageText, data)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (h *Hub) pingLoop(cl *client) {
	pingEvery := h.core.env.Limits.WSPing
	if pingEvery <= 0 {
		pingEvery = 25 * time.Second
	}
	deadAfter := h.core.env.Limits.WSDead
	if deadAfter <= 0 {
		deadAfter = 60 * time.Second
	}
	tickEvery := min(pingEvery, deadAfter/12)
	if tickEvery < 5*time.Millisecond {
		tickEvery = 5 * time.Millisecond
	}
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		select {
		case <-cl.done:
			return
		case <-t.C:
			now := h.now()
			heard := time.Unix(0, cl.lastHeard.Load())
			if now.Sub(heard) >= deadAfter {
				cl.closeNow()
				return
			}
			lastPing := time.Unix(0, cl.lastPingSent.Load())
			if now.Sub(lastPing) >= pingEvery {
				cl.lastPingSent.Store(now.UnixNano())
				cl.pushBytes(pingFrameBytes)
			}
		}
	}
}

func wsClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
