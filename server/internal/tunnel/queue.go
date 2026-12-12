package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/web"
)

// Queue errors (the code is the text, so it can go straight into a JSON answer).
var (
	ErrQueuePending      = errors.New("queue.pending")
	ErrQueueFull         = errors.New("queue.full")
	ErrQueueUnknownChild = errors.New("queue.unknown_child")
)

// Drop codes the VPS itself sets (the PC sets its own on an ack).
const (
	CodeQueueExpired  = "queue.expired"
	CodeQueueRevoked  = "queue.revoked"
	CodeQueueStaleDay = "queue.stale_day"
)

// Request kinds the PC knows (the "requestType" of POST /api/request).
const (
	KindExtension      = "extension"
	KindScheduleChange = "schedule_change"
)

const (
	maxPayload = 2048
	// resolvedKeep is how long a finished item stays visible on the portal.
	resolvedKeep = 24 * time.Hour
	ackWait      = 30 * time.Second
	ackTries     = 3
)

type deviceKey struct{}

// WithDevice tells Enqueue which linked device made the ask, so that revoking
// the device before delivery drops the item.
func WithDevice(ctx context.Context, deviceID string) context.Context {
	return context.WithValue(ctx, deviceKey{}, deviceID)
}

// OfflineQueue is the SQLite-backed queue of child asks made while the PC is
// off. It never grants anything: the PC turns an item into an ordinary request.
type OfflineQueue struct {
	d  app.Deps
	mu sync.Mutex // serialises the count-then-insert of Enqueue

	smu  sync.Mutex
	sess map[string]*session
}

type session struct {
	ctx context.Context
	ack chan int64
}

func newQueue(d app.Deps) *OfflineQueue {
	return &OfflineQueue{d: d, sess: map[string]*session{}}
}

func (q *OfflineQueue) now() time.Time {
	if q.d.Now != nil {
		return q.d.Now()
	}
	return time.Now()
}

func (q *OfflineQueue) loc() *time.Location {
	if q.d.Cfg.Location != nil {
		return q.d.Cfg.Location
	}
	return time.Local
}

// Enqueue stores one ask. The PC is the one that has this child in its hello.
// Errors: ErrQueuePending (one open item per child per kind), ErrQueueFull
// (5 per child, 20 per PC), ErrQueueUnknownChild.
func (q *OfflineQueue) Enqueue(ctx context.Context, childSid, kind string, payload json.RawMessage) (int64, error) {
	if len(payload) > maxPayload || !json.Valid(payload) || kind == "" || len(kind) > 40 {
		return 0, errors.New("queue.bad_payload")
	}
	dev, _ := ctx.Value(deviceKey{}).(string)
	q.mu.Lock()
	defer q.mu.Unlock()
	var pcID string
	if err := q.d.DB.QueryRowContext(ctx, `SELECT pc_id FROM children WHERE sid = ? LIMIT 1`, childSid).Scan(&pcID); err != nil {
		return 0, ErrQueueUnknownChild
	}
	var sameKind, perChild, perPC int
	err := q.d.DB.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(child_sid = ? AND kind = ?),0), COALESCE(SUM(child_sid = ?),0), COUNT(*)
		FROM queue WHERE pc_id = ? AND status = 'queued'`, childSid, kind, childSid, pcID).Scan(&sameKind, &perChild, &perPC)
	if err != nil {
		return 0, err
	}
	switch {
	case sameKind > 0:
		return 0, ErrQueuePending
	case perChild >= q.d.Limits.QueuePerChild, perPC >= q.d.Limits.QueuePerPC:
		return 0, ErrQueueFull
	}
	now := q.now()
	res, err := q.d.DB.ExecContext(ctx, `INSERT INTO queue(pc_id, child_sid, kind, payload, created_at, expires_at, device_id)
		VALUES(?,?,?,?,?,?,?)`, pcID, childSid, kind, string(payload), now.Unix(), now.Add(q.d.Limits.QueueLife).Unix(), dev)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

type row struct {
	seq               int64
	childSid, kind    string
	payload, deviceID string
	createdAt, expiry int64
}

func (q *OfflineQueue) next(pcID string) (row, bool) {
	var r row
	err := q.d.DB.QueryRow(`SELECT seq, child_sid, kind, payload, created_at, expires_at, device_id
		FROM queue WHERE pc_id = ? AND status = 'queued' ORDER BY seq LIMIT 1`, pcID).
		Scan(&r.seq, &r.childSid, &r.kind, &r.payload, &r.createdAt, &r.expiry, &r.deviceID)
	return r, err == nil
}

func (q *OfflineQueue) resolve(seq int64, status, code string) {
	q.d.DB.Exec(`UPDATE queue SET status = ?, code = ?, resolved_at = ? WHERE seq = ? AND status = 'queued'`,
		status, code, q.now().Unix(), seq)
}

// precheck returns a drop code when the VPS already knows the item is dead.
func (q *OfflineQueue) precheck(r row) string {
	now := q.now()
	if !now.Before(time.Unix(r.expiry, 0)) {
		return CodeQueueExpired
	}
	if r.deviceID != "" {
		var st string
		if err := q.d.DB.QueryRow(`SELECT status FROM devices WHERE device_id = ?`, r.deviceID).Scan(&st); err != nil || st == "revoked" || st == "declined" || st == "expired" || st == "superseded" {
			return CodeQueueRevoked
		}
	}
	if r.kind == KindExtension {
		loc := q.loc()
		y1, m1, d1 := time.Unix(r.createdAt, 0).In(loc).Date()
		y2, m2, d2 := now.In(loc).Date()
		if y1 != y2 || m1 != m2 || d1 != d2 {
			return CodeQueueStaleDay
		}
	}
	return ""
}

// onHello starts (or keeps) the delivery loop for the connection that just
// said hello. It must not block: the read loop that called it has to go on
// reading, because the acks arrive there.
func (q *OfflineQueue) onHello(ctx context.Context, pcID string, send func(v any) error) {
	q.smu.Lock()
	if s := q.sess[pcID]; s != nil && s.ctx == ctx {
		q.smu.Unlock() // a second hello on the same connection: the loop is already running
		return
	}
	s := &session{ctx: ctx, ack: make(chan int64, 8)}
	q.sess[pcID] = s
	q.smu.Unlock()
	go q.deliver(s, pcID, send)
}

func (q *OfflineQueue) deliver(s *session, pcID string, send func(v any) error) {
	defer func() {
		q.smu.Lock()
		if q.sess[pcID] == s {
			delete(q.sess, pcID)
		}
		q.smu.Unlock()
	}()
	for s.ctx.Err() == nil {
		r, ok := q.next(pcID)
		if !ok {
			return
		}
		if code := q.precheck(r); code != "" {
			q.resolve(r.seq, "dropped", code)
			continue
		}
		if !q.sendAndWait(s, r, send) {
			return
		}
	}
}

// sendAndWait delivers one frame and waits for its ack; false ends the loop
// (connection gone or the PC stayed silent). The row is left queued then, and
// the next hello sends the same seq again.
func (q *OfflineQueue) sendAndWait(s *session, r row, send func(v any) error) bool {
	frame := Queue{Type: TypeQueue, Seq: r.seq, ChildSid: r.childSid, Kind: r.kind, Payload: json.RawMessage(r.payload), CreatedAt: r.createdAt}
	for try := 0; try < ackTries; try++ {
		if send(frame) != nil {
			return false
		}
		t := time.NewTimer(ackWait)
	wait:
		for {
			select {
			case seq := <-s.ack:
				if seq == r.seq {
					t.Stop()
					return true
				}
			case <-t.C:
				break wait
			case <-s.ctx.Done():
				t.Stop()
				return false
			}
		}
	}
	return false
}

// onAck records the PC's answer. It is idempotent: only a queued row changes.
func (q *OfflineQueue) onAck(_ context.Context, pcID string, a Ack) {
	switch a.Result {
	case AckApplied:
		q.resolve(a.Seq, "applied", "")
	case AckDropped:
		code := a.Code
		if len(code) > 64 {
			code = code[:64]
		}
		q.resolve(a.Seq, "dropped", code)
	default:
		return
	}
	q.smu.Lock()
	s := q.sess[pcID]
	q.smu.Unlock()
	if s != nil {
		select {
		case s.ack <- a.Seq:
		default:
		}
	}
}

// ---- state for the portal and the offline page ----

type queuedItem struct {
	Kind      string `json:"kind"`
	Minutes   int    `json:"minutes,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	Status    string `json:"status"`
	Code      string `json:"code,omitempty"`
}

// ForChild lists the child's open items and those resolved in the last 24 h.
func (q *OfflineQueue) ForChild(childSid string) []queuedItem {
	out := []queuedItem{}
	rows, err := q.d.DB.Query(`SELECT kind, payload, created_at, status, COALESCE(code,'') FROM queue
		WHERE child_sid = ? AND (status = 'queued' OR resolved_at >= ?) ORDER BY seq`, childSid, q.now().Add(-resolvedKeep).Unix())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var it queuedItem
		var payload string
		if rows.Scan(&it.Kind, &payload, &it.CreatedAt, &it.Status, &it.Code) != nil {
			continue
		}
		var p struct {
			Minutes int `json:"minutes"`
		}
		json.Unmarshal([]byte(payload), &p)
		it.Minutes = p.Minutes
		out = append(out, it)
	}
	return out
}

// ---- HTTP: the offline hook ----

func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// offlineHook answers a child's portal calls while the PC is off. It returns
// true when it wrote the response; false leaves the default (503 / redirect).
func (q *OfflineQueue) offlineHook(w http.ResponseWriter, r *http.Request, id app.Identity) bool {
	if id.Role != RoleChild {
		return false
	}
	p := r.URL.Path
	switch {
	case p == "/api/request/state" && r.Method == http.MethodGet:
		jsonOut(w, http.StatusOK, map[string]any{"pcOffline": true, "queued": q.ForChild(id.ChildSid)})
		return true
	case p == "/api/request" && r.Method == http.MethodPost:
		q.handleAsk(w, r, id)
		return true
	case (p == "/request" || strings.HasPrefix(p, "/request/")) && r.Method == http.MethodGet:
		web.Page("pcoff.html")(w, r)
		return true
	}
	return false
}

func (q *OfflineQueue) handleAsk(w http.ResponseWriter, r *http.Request, id app.Identity) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(q.d.Limits.MaxRequestBody)))
	if err != nil {
		jsonOut(w, http.StatusRequestEntityTooLarge, map[string]string{"code": "too_large"})
		return
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		jsonOut(w, http.StatusBadRequest, map[string]string{"code": "bad_body"})
		return
	}
	kind := KindExtension
	if raw, ok := m["requestType"]; ok {
		var s string
		json.Unmarshal(raw, &s)
		kind = strings.ToLower(s)
	}
	if kind != KindExtension && kind != KindScheduleChange {
		jsonOut(w, http.StatusBadRequest, map[string]string{"code": "bad_kind"})
		return
	}
	delete(m, "username") // the PC forces the child from childSid anyway
	payload, _ := json.Marshal(m)
	seq, err := q.Enqueue(WithDevice(r.Context(), id.DeviceID), id.ChildSid, kind, payload)
	switch {
	case err == nil:
		jsonOut(w, http.StatusAccepted, map[string]any{"queued": true, "seq": seq})
	case errors.Is(err, ErrQueuePending), errors.Is(err, ErrQueueFull):
		jsonOut(w, http.StatusConflict, map[string]string{"code": err.Error()})
	case errors.Is(err, ErrQueueUnknownChild):
		jsonOut(w, http.StatusConflict, map[string]string{"code": err.Error()})
	default:
		jsonOut(w, http.StatusBadRequest, map[string]string{"code": "bad_body"})
	}
}

// ---- HTTP: the admin offline page ----

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if identify(r).Role != RoleAdmin {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				jsonErr(w, http.StatusUnauthorized, "unauthorized")
			} else {
				redirect(w, r, "/v/login.html?next=%2Fadmin")
			}
			return
		}
		next(w, r)
	}
}

// handleOffline feeds /v/offline.html: queued asks per child, linked devices
// and passkeys (read only), all from the VPS's own data and ops.
func (s *Server) handleOffline(w http.ResponseWriter, r *http.Request) {
	var pcID string
	s.d.DB.QueryRow(`SELECT pc_id FROM pcs WHERE revoked_at IS NULL ORDER BY created_at LIMIT 1`).Scan(&pcID)
	out := map[string]any{"queuedByChild": s.queue.byChild(pcID), "devices": []any{}, "passkeys": []any{}}
	for key, op := range map[string]string{"devices": OpDevicesList, "passkeys": OpPasskeysList} {
		if h := opFor(op); h != nil {
			if v, err := h(r.Context(), pcID, json.RawMessage(`{}`)); err == nil {
				out[key] = v
			}
		}
	}
	jsonOut(w, http.StatusOK, out)
}

func (q *OfflineQueue) byChild(pcID string) []map[string]any {
	out := []map[string]any{}
	rows, err := q.d.DB.Query(`SELECT c.sid, c.name, COUNT(qu.seq) FROM children c
		LEFT JOIN queue qu ON qu.child_sid = c.sid AND qu.pc_id = c.pc_id AND qu.status = 'queued'
		WHERE c.pc_id = ? GROUP BY c.sid, c.name ORDER BY c.name`, pcID)
	if err != nil {
		return out
	}
	type kid struct {
		sid, name string
		n         int
	}
	var kids []kid
	for rows.Next() {
		var k kid
		if rows.Scan(&k.sid, &k.name, &k.n) == nil {
			kids = append(kids, k)
		}
	}
	rows.Close() // the pool has one connection: release it before the next query
	for _, k := range kids {
		out = append(out, map[string]any{"childSid": k.sid, "name": k.name, "queued": k.n, "items": q.openItems(k.sid)})
	}
	return out
}

func (q *OfflineQueue) openItems(sid string) []queuedItem {
	all := q.ForChild(sid)
	open := all[:0]
	for _, it := range all {
		if it.Status == "queued" {
			open = append(open, it)
		}
	}
	return open
}
