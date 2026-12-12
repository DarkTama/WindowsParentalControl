package family

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

const dedupeTTL = 48 * time.Hour

type queueEnqueuer interface {
	Enqueue(ctx context.Context, childSid, kind string, payload json.RawMessage) (int64, error)
}

type askKey struct {
	personID int64
	clientID string
}

type keyLock struct {
	mu   sync.Mutex
	refs int
}

type askInFlight struct {
	mu    sync.Mutex
	locks map[askKey]*keyLock
}

func (a *askInFlight) lock(k askKey) func() {
	a.mu.Lock()
	if a.locks == nil {
		a.locks = map[askKey]*keyLock{}
	}
	kl, ok := a.locks[k]
	if !ok {
		kl = &keyLock{}
		a.locks[k] = kl
	}
	kl.refs++
	a.mu.Unlock()

	kl.mu.Lock()
	return func() {
		kl.mu.Unlock()
		a.mu.Lock()
		kl.refs--
		if kl.refs == 0 {
			delete(a.locks, k)
		}
		a.mu.Unlock()
	}
}

type askReq struct {
	ClientID   string `json:"clientId"`
	Kind       string `json:"kind"`
	Minutes    int    `json:"minutes"`
	Reason     string `json:"reason"`
	TargetDate string `json:"targetDate"`
	Start      string `json:"start"`
	End        string `json:"end"`
}

func validClientID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func validHHMM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	_, err := time.Parse("15:04", s)
	return err == nil
}

func (f *familyService) handleAsk(w http.ResponseWriter, r *http.Request) {
	p, ok := f.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleChild {
		writeFamErr(w, http.StatusForbidden, "forbidden")
		return
	}
	var req askReq
	if !decodeSmallJSON(w, r, &req) {
		return
	}
	req.ClientID = strings.TrimSpace(req.ClientID)
	if !validClientID(req.ClientID) {
		writeFamErr(w, http.StatusBadRequest, "bad_client_id")
		return
	}
	req.Kind = strings.TrimSpace(req.Kind)
	switch req.Kind {
	case "extra_time", "schedule", "day_off", "turn":
	default:
		writeFamErr(w, http.StatusBadRequest, "bad_kind")
		return
	}

	ctx := r.Context()
	childSid, _, err := f.childSidByPerson(ctx, p.PersonID)
	if err != nil {
		writeFamErr(w, http.StatusForbidden, "forbidden")
		return
	}

	// Serialize concurrent retries sharing the same (person, clientId) so only
	// one request reaches the PC or queue.
	if f.askLocks == nil {
		f.askMu.Lock()
		if f.askLocks == nil {
			f.askLocks = &askInFlight{}
		}
		f.askMu.Unlock()
	}
	unlock := f.askLocks.lock(askKey{personID: p.PersonID, clientID: req.ClientID})
	defer unlock()

	if status, raw, hit := f.lookupAskDedupe(ctx, p.PersonID, req.ClientID); hit {
		writeRawJSON(w, status, raw)
		return
	}

	var status int
	var resp []byte
	if f.pcOnline() {
		status, resp = f.forwardAskOnline(ctx, p.CredentialID, childSid, req)
	} else {
		status, resp = f.enqueueAskOffline(ctx, p.PersonID, p.CredentialID, childSid, req)
	}

	if status < 500 {
		f.storeAskDedupe(ctx, p.PersonID, req.ClientID, status, resp)
	}
	writeRawJSON(w, status, resp)
}

func (f *familyService) lookupAskDedupe(ctx context.Context, personID int64, clientID string) (int, []byte, bool) {
	cutoff := f.now().Add(-dedupeTTL).Unix()
	var status int
	var raw string
	err := f.d.DB.QueryRowContext(ctx,
		`SELECT status, response FROM fam_ask_dedupe WHERE person_id=? AND client_id=? AND created_at >= ?`,
		personID, clientID, cutoff).Scan(&status, &raw)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return 0, nil, false
	}
	return status, []byte(raw), true
}

func (f *familyService) storeAskDedupe(ctx context.Context, personID int64, clientID string, status int, resp []byte) {
	_, _ = f.d.DB.ExecContext(ctx,
		`INSERT OR REPLACE INTO fam_ask_dedupe(person_id, client_id, status, response, created_at) VALUES(?,?,?,?,?)`,
		personID, clientID, status, string(resp), f.now().Unix())
}

func (f *familyService) forwardAskOnline(ctx context.Context, deviceID, childSid string, req askReq) (int, []byte) {
	var pcPath string
	var pcPayload map[string]any

	switch req.Kind {
	case "turn":
		pcPath = "/api/turn"
		pcPayload = map[string]any{}
	case "extra_time":
		pcPath = "/api/request"
		pcPayload = map[string]any{
			"requestType": tunnel.KindExtension,
			"minutes":     req.Minutes,
			"reason":      req.Reason,
		}
	case "schedule":
		pcPath = "/api/request"
		pcPayload = map[string]any{
			"requestType": tunnel.KindScheduleChange,
			"minutes":     req.Minutes,
			"reason":      req.Reason,
			"targetDate":  req.TargetDate,
		}
		if req.Start != "" {
			pcPayload["requestedStart"] = req.Start
		}
		if req.End != "" {
			pcPayload["requestedEnd"] = req.End
		}
	case "day_off":
		tmpl := f.dayOffTemplate(ctx)
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "Libur"
		}
		pcPath = "/api/request"
		pcPayload = map[string]any{
			"requestType":    tunnel.KindScheduleChange,
			"minutes":        tmpl.Minutes,
			"reason":         reason,
			"targetDate":     req.TargetDate,
			"requestedStart": tmpl.Start,
			"requestedEnd":   tmpl.End,
		}
	}

	body, _ := json.Marshal(pcPayload)
	res, err := f.d.Tunnel.Forward(ctx, app.Req{
		Method:   http.MethodPost,
		Path:     pcPath,
		Headers:  map[string]string{"content-type": "application/json"},
		Body:     body,
		Identity: app.Identity{Role: RoleChild, ChildSid: childSid, DeviceID: deviceID},
	})
	if err != nil {
		switch {
		case errors.Is(err, tunnel.ErrOffline):
			return http.StatusServiceUnavailable, mustJSON(map[string]string{"code": "pc_offline"})
		case errors.Is(err, tunnel.ErrTimeout):
			return http.StatusGatewayTimeout, mustJSON(map[string]string{"code": "pc_timeout"})
		default:
			return http.StatusBadGateway, mustJSON(map[string]string{"code": "bad_gateway"})
		}
	}
	if len(res.Body) > 0 && json.Valid(res.Body) {
		return res.Status, res.Body
	}
	if res.Status >= 400 {
		return res.Status, mustJSON(map[string]string{"code": "pc_error"})
	}
	return res.Status, mustJSON(map[string]bool{"success": true})
}

func (f *familyService) enqueueAskOffline(ctx context.Context, personID int64, deviceID, childSid string, req askReq) (int, []byte) {
	if req.Kind == "turn" {
		return http.StatusServiceUnavailable, mustJSON(map[string]string{"code": "turn.pc_off"})
	}

	var qKind string
	var pcPayload map[string]any
	var cardPayload map[string]any

	switch req.Kind {
	case "extra_time":
		reason := cleanLine(req.Reason, 200)
		if req.Minutes <= 0 || req.Minutes > 120 || reason == "" {
			return http.StatusBadRequest, mustJSON(map[string]string{"code": "request.minutes_extension"})
		}
		qKind = tunnel.KindExtension
		pcPayload = map[string]any{
			"requestType": tunnel.KindExtension,
			"minutes":     req.Minutes,
			"reason":      reason,
		}
		cardPayload = map[string]any{
			"minutes": req.Minutes,
			"reason":  reason,
		}

	case "schedule":
		reason := cleanLine(req.Reason, 200)
		if req.Minutes <= 0 || req.Minutes > 480 || reason == "" {
			return http.StatusBadRequest, mustJSON(map[string]string{"code": "request.minutes_schedule"})
		}
		if _, err := time.Parse("2006-01-02", req.TargetDate); err != nil {
			return http.StatusBadRequest, mustJSON(map[string]string{"code": "request.bad_date"})
		}
		if (req.Start != "" && !validHHMM(req.Start)) || (req.End != "" && !validHHMM(req.End)) {
			return http.StatusBadRequest, mustJSON(map[string]string{"code": "bad_time"})
		}
		qKind = tunnel.KindScheduleChange
		pcPayload = map[string]any{
			"requestType": tunnel.KindScheduleChange,
			"minutes":     req.Minutes,
			"reason":      reason,
			"targetDate":  req.TargetDate,
		}
		cardPayload = map[string]any{
			"minutes":    req.Minutes,
			"reason":     reason,
			"targetDate": req.TargetDate,
		}
		if req.Start != "" {
			pcPayload["requestedStart"] = req.Start
			cardPayload["start"] = req.Start
		}
		if req.End != "" {
			pcPayload["requestedEnd"] = req.End
			cardPayload["end"] = req.End
		}

	case "day_off":
		if _, err := time.Parse("2006-01-02", req.TargetDate); err != nil {
			return http.StatusBadRequest, mustJSON(map[string]string{"code": "request.bad_date"})
		}
		tmpl := f.dayOffTemplate(ctx)
		reason := cleanLine(req.Reason, 200)
		if reason == "" {
			reason = "Libur"
		}
		qKind = tunnel.KindScheduleChange
		pcPayload = map[string]any{
			"requestType":    tunnel.KindScheduleChange,
			"minutes":        tmpl.Minutes,
			"reason":         reason,
			"targetDate":     req.TargetDate,
			"requestedStart": tmpl.Start,
			"requestedEnd":   tmpl.End,
		}
		cardPayload = map[string]any{
			"minutes":    tmpl.Minutes,
			"reason":     reason,
			"targetDate": req.TargetDate,
			"start":      tmpl.Start,
			"end":        tmpl.End,
		}
	}

	enq, ok := f.d.Tunnel.(queueEnqueuer)
	if !ok {
		return http.StatusServiceUnavailable, mustJSON(map[string]string{"code": "pc_offline"})
	}
	rawPayload, _ := json.Marshal(pcPayload)
	seq, err := enq.Enqueue(tunnel.WithDevice(ctx, deviceID), childSid, qKind, rawPayload)
	if err != nil {
		switch {
		case errors.Is(err, tunnel.ErrQueuePending), errors.Is(err, tunnel.ErrQueueFull), errors.Is(err, tunnel.ErrQueueUnknownChild):
			return http.StatusConflict, mustJSON(map[string]string{"code": err.Error()})
		default:
			return http.StatusBadRequest, mustJSON(map[string]string{"code": "bad_body"})
		}
	}

	card, err := f.createQueuedCard(ctx, personID, childSid, req.Kind, seq, cardPayload)
	if err != nil {
		return http.StatusInternalServerError, mustJSON(map[string]string{"code": "server"})
	}
	return http.StatusAccepted, mustJSON(map[string]any{
		"queued": true,
		"seq":    seq,
		"cardId": card.CardID,
		"state":  card.State,
		"card":   card,
	})
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func writeRawJSON(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}
