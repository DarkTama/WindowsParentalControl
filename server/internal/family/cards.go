package family

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

const pushPreviewMaxRunes = 80

func init() {
	chat.RegisterKind("card", chat.Kind{
		Validate: func(body string, payload json.RawMessage) error {
			if !utf8.ValidString(body) {
				return errors.New("bad body")
			}
			if len(payload) == 0 || !json.Valid(payload) {
				return errors.New("bad card payload")
			}
			return nil
		},
		PushText: cardPushText,
		// A request, or its decision, opens the Waktu / Keluarga tab, not the thread.
		PushURL: func(chat.Message) string { return "/?tab=fam" },
	})
	chat.RegisterKind("system", chat.Kind{
		Validate: func(body string, _ json.RawMessage) error {
			if strings.TrimSpace(body) == "" {
				return errors.New("empty system line")
			}
			if !utf8.ValidString(body) || utf8.RuneCountInString(body) > chat.DefaultLimits().MessageChars {
				return errors.New("bad system line")
			}
			return nil
		},
		PushText: func(m chat.Message) string {
			return cleanLine(m.Body, pushPreviewMaxRunes)
		},
	})
}

func cardPushText(m chat.Message) string {
	var v struct {
		Kind    string         `json:"kind"`
		State   string         `json:"state"`
		Payload map[string]any `json:"payload"`
	}
	if json.Unmarshal(m.Payload, &v) != nil {
		return "Permintaan baru"
	}
	var base string
	switch v.Kind {
	case "extra_time":
		base = "Permintaan tambahan waktu"
		if mins, ok := numberFromAny(v.Payload["minutes"]); ok && mins > 0 {
			base = fmt.Sprintf("Permintaan tambahan waktu +%d menit", mins)
		}
	case "schedule":
		base = "Permintaan ubah jadwal"
	case "day_off":
		base = "Permintaan libur"
	case "turn":
		base = "Permintaan giliran"
	case "link":
		base = "Permintaan tautan HP"
	default:
		base = "Permintaan baru"
	}
	return cleanLine(base, pushPreviewMaxRunes)
}

func numberFromAny(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	case json.Number:
		n, err := x.Int64()
		return int(n), err == nil
	default:
		return 0, false
	}
}

// CardView is the wire representation of a parental card inside chat_msg.payload
// and WebSocket card frames.
type CardView struct {
	CardID   int64          `json:"cardId"`
	Kind     string         `json:"kind"`
	RefKind  string         `json:"refKind"`
	RefID    string         `json:"refId,omitempty"`
	State    string         `json:"state"`
	ChildSid string         `json:"childSid,omitempty"`
	QueueSeq *int64         `json:"queueSeq,omitempty"`
	Payload  map[string]any `json:"payload"`
}

// CardFrame is the WebSocket frame pushed when a card is created or changes state.
type CardFrame struct {
	Type  string   `json:"t"`
	Conv  int64    `json:"conv"`
	MsgID int64    `json:"msgId"`
	Card  CardView `json:"card"`
}

func isValidCardKind(k string) bool {
	switch k {
	case "extra_time", "schedule", "day_off", "turn", "link":
		return true
	}
	return false
}

func isValidRefKind(k string) bool {
	switch k {
	case "grace", "turn", "link":
		return true
	}
	return false
}

func isValidCardState(s string) bool {
	switch s {
	case "queued", "pending", "approved", "partial", "declined", "cancelled", "expired", "dropped", "superseded":
		return true
	}
	return false
}

func isFinalCardState(s string) bool {
	switch s {
	case "approved", "partial", "declined", "cancelled", "expired", "dropped", "superseded":
		return true
	}
	return false
}

type storedCard struct {
	ID            int64
	MsgID         int64
	ConvID        int64
	ChildPersonID int64
	ChildSid      string
	Kind          string
	RefKind       string
	RefID         string
	QueueSeq      sql.NullInt64
	State         string
	PayloadRaw    string
}

func (s storedCard) view() CardView {
	p := map[string]any{}
	if s.PayloadRaw != "" {
		_ = json.Unmarshal([]byte(s.PayloadRaw), &p)
	}
	var seq *int64
	if s.QueueSeq.Valid {
		v := s.QueueSeq.Int64
		seq = &v
	}
	return CardView{
		CardID:   s.ID,
		Kind:     s.Kind,
		RefKind:  s.RefKind,
		RefID:    s.RefID,
		State:    s.State,
		ChildSid: s.ChildSid,
		QueueSeq: seq,
		Payload:  p,
	}
}

func (f *familyService) handleCardUpsertOp(ctx context.Context, _ string, raw json.RawMessage) (any, error) {
	var args CardUpsertArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, errors.New("bad_card")
	}
	view, err := f.upsertCard(ctx, args)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "cardId": view.CardID, "state": view.State}, nil
}

func (f *familyService) upsertCard(ctx context.Context, args CardUpsertArgs) (CardView, error) {
	if !isValidRefKind(args.RefKind) || strings.TrimSpace(args.RefID) == "" || strings.TrimSpace(args.ChildSid) == "" {
		return CardView{}, errors.New("bad_card_ref")
	}
	if !isValidCardKind(args.Kind) || !isValidCardState(args.State) {
		return CardView{}, errors.New("bad_card_state")
	}

	f.cardsMu.Lock()
	defer f.cardsMu.Unlock()

	existing, found, err := f.findCardForUpsert(ctx, args.RefKind, args.RefID, args.QueueSeq)
	if err != nil {
		return CardView{}, err
	}
	if found {
		return f.updateExistingCardLocked(ctx, existing, args)
	}

	childPersonID, _, err := f.childPersonBySid(ctx, args.ChildSid)
	if err != nil {
		return CardView{}, errors.New("unknown_child")
	}
	convID, err := f.childDirectConv(ctx, childPersonID)
	if err != nil {
		return CardView{}, err
	}

	payload := copyMap(args.Payload)
	view := CardView{
		Kind:     args.Kind,
		RefKind:  args.RefKind,
		RefID:    args.RefID,
		State:    args.State,
		ChildSid: args.ChildSid,
		QueueSeq: args.QueueSeq,
		Payload:  payload,
	}
	msgID, cardID, err := f.insertNewCardLocked(ctx, convID, childPersonID, view)
	if err != nil {
		return CardView{}, err
	}
	view.CardID = cardID
	f.broadcastCard(convID, msgID, view)
	return view, nil
}

func (f *familyService) createQueuedCard(ctx context.Context, childPersonID int64, childSid, kind string, queueSeq int64, payload map[string]any) (CardView, error) {
	f.cardsMu.Lock()
	defer f.cardsMu.Unlock()

	convID, err := f.childDirectConv(ctx, childPersonID)
	if err != nil {
		return CardView{}, err
	}
	seq := queueSeq
	view := CardView{
		Kind:     kind,
		RefKind:  "grace",
		State:    "queued",
		ChildSid: childSid,
		QueueSeq: &seq,
		Payload:  copyMap(payload),
	}
	msgID, cardID, err := f.insertNewCardLocked(ctx, convID, childPersonID, view)
	if err != nil {
		return CardView{}, err
	}
	view.CardID = cardID
	f.broadcastCard(convID, msgID, view)
	return view, nil
}

func (f *familyService) insertNewCardLocked(ctx context.Context, convID, childPersonID int64, view CardView) (int64, int64, error) {
	msgJSON, _ := json.Marshal(view)
	msg, err := f.core.PostSystem(ctx, convID, "card", "", msgJSON)
	if err != nil {
		return 0, 0, err
	}
	now := f.now().Unix()
	payloadBytes, _ := json.Marshal(view.Payload)
	var refID any
	if view.RefID != "" {
		refID = view.RefID
	}
	var seq any
	if view.QueueSeq != nil {
		seq = *view.QueueSeq
	}
	res, err := f.d.DB.ExecContext(ctx,
		`INSERT INTO fam_card(msg_id, child_person_id, kind, ref_kind, ref_id, queue_seq, state, payload, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?)`,
		msg.ID, childPersonID, view.Kind, view.RefKind, refID, seq, view.State, string(payloadBytes), now, now)
	if err != nil {
		return 0, 0, err
	}
	cardID, err := res.LastInsertId()
	if err != nil {
		return 0, 0, err
	}
	view.CardID = cardID
	fullJSON, _ := json.Marshal(view)
	_, _ = f.d.DB.ExecContext(ctx, `UPDATE chat_msg SET payload=? WHERE id=?`, string(fullJSON), msg.ID)
	return msg.ID, cardID, nil
}

func (f *familyService) updateExistingCardLocked(ctx context.Context, cur storedCard, args CardUpsertArgs) (CardView, error) {
	nextState := cur.State
	if !isFinalCardState(cur.State) {
		nextState = args.State
	} else if cur.State == "approved" && args.State == "partial" {
		// Allow PC's CardUpsert to refine an optimistic "approved" to "partial".
		nextState = "partial"
	}

	nextKind := args.Kind
	if cur.Kind == "day_off" && args.Kind == "schedule" {
		// A day_off ask turns into a schedule_change on the PC, but stays a day_off card in chat.
		nextKind = "day_off"
	}

	merged := map[string]any{}
	if cur.PayloadRaw != "" {
		_ = json.Unmarshal([]byte(cur.PayloadRaw), &merged)
	}
	for k, v := range args.Payload {
		if v != nil {
			merged[k] = v
		}
	}
	payloadBytes, _ := json.Marshal(merged)
	nextPayload := string(payloadBytes)

	nextSeq := cur.QueueSeq
	if args.QueueSeq != nil && *args.QueueSeq > 0 && !cur.QueueSeq.Valid {
		nextSeq = sql.NullInt64{Int64: *args.QueueSeq, Valid: true}
	}

	if nextState == cur.State && nextKind == cur.Kind && cur.RefKind == args.RefKind &&
		cur.RefID == args.RefID && nextPayload == cur.PayloadRaw && nextSeq == cur.QueueSeq {
		return cur.view(), nil
	}

	var seqVal any
	if nextSeq.Valid {
		seqVal = nextSeq.Int64
	}
	now := f.now().Unix()
	if _, err := f.d.DB.ExecContext(ctx,
		`UPDATE fam_card SET kind=?, ref_kind=?, ref_id=?, queue_seq=?, state=?, payload=?, updated_at=? WHERE id=?`,
		nextKind, args.RefKind, args.RefID, seqVal, nextState, nextPayload, now, cur.ID); err != nil {
		return CardView{}, err
	}

	cur.Kind = nextKind
	cur.RefKind = args.RefKind
	cur.RefID = args.RefID
	cur.QueueSeq = nextSeq
	oldState := cur.State
	cur.State = nextState
	cur.PayloadRaw = nextPayload

	view := cur.view()
	f.syncCardMessagePayloadLocked(ctx, cur.MsgID, view)
	f.broadcastCard(cur.ConvID, cur.MsgID, view)
	if oldState == "queued" && nextState == "pending" {
		f.pushAdminCard(ctx, cur.ConvID, cur.MsgID, view)
	}
	return view, nil
}

func (f *familyService) syncCardMessagePayloadLocked(ctx context.Context, msgID int64, view CardView) {
	msgJSON, _ := json.Marshal(view)
	_, _ = f.d.DB.ExecContext(ctx, `UPDATE chat_msg SET payload=? WHERE id=? AND deleted_at IS NULL`, string(msgJSON), msgID)
}

func (f *familyService) pushAdminCard(ctx context.Context, convID, msgID int64, view CardView) {
	p := f.core.Env().Pusher
	if p == nil {
		return
	}
	adminID := f.adminPersonID(ctx)
	if adminID <= 0 {
		return
	}
	msgJSON, _ := json.Marshal(view)
	p.Notify(ctx, adminID, chat.PushMessage{
		Title:  "Pemberitahuan",
		Body:   cardPushText(chat.Message{ID: msgID, ConvID: convID, Kind: "card", Payload: msgJSON}),
		Tag:    fmt.Sprintf("conv-%d", convID),
		URL:    "/?tab=fam", // a request waiting for the admin opens the Keluarga tab, not the thread
		ConvID: convID,
		MsgID:  msgID,
		Urgent: true,
	})
}

func (f *familyService) broadcastCard(convID, msgID int64, view CardView) {
	if h := f.getHub(); h != nil && convID > 0 {
		h.Broadcast(convID, CardFrame{
			Type:  "card",
			Conv:  convID,
			MsgID: msgID,
			Card:  view,
		})
	}
}

func (f *familyService) onAck(ctx context.Context, _ string, a tunnel.Ack) {
	if a.Seq <= 0 {
		return
	}
	f.cardsMu.Lock()
	defer f.cardsMu.Unlock()

	cur, found, err := f.loadCard(ctx, `c.queue_seq=?`, a.Seq)
	if err != nil || !found || cur.State != "queued" {
		return
	}
	var nextState string
	switch a.Result {
	case tunnel.AckApplied:
		nextState = "pending"
	case tunnel.AckDropped:
		nextState = "dropped"
	default:
		return
	}
	merged := map[string]any{}
	if cur.PayloadRaw != "" {
		_ = json.Unmarshal([]byte(cur.PayloadRaw), &merged)
	}
	if a.Result == tunnel.AckDropped && a.Code != "" {
		merged["dropCode"] = a.Code
	}
	payloadBytes, _ := json.Marshal(merged)
	nextPayload := string(payloadBytes)
	if _, err := f.d.DB.ExecContext(ctx, `UPDATE fam_card SET state=?, payload=?, updated_at=? WHERE id=? AND state='queued'`,
		nextState, nextPayload, f.now().Unix(), cur.ID); err != nil {
		return
	}
	cur.State = nextState
	cur.PayloadRaw = nextPayload
	view := cur.view()
	f.syncCardMessagePayloadLocked(ctx, cur.MsgID, view)
	f.broadcastCard(cur.ConvID, cur.MsgID, view)
	if nextState == "pending" {
		f.pushAdminCard(ctx, cur.ConvID, cur.MsgID, view)
	}
}

func (f *familyService) findCardForUpsert(ctx context.Context, refKind, refID string, queueSeq *int64) (storedCard, bool, error) {
	c, found, err := f.loadCard(ctx, `c.ref_kind=? AND c.ref_id=?`, refKind, refID)
	if err != nil || found {
		return c, found, err
	}
	if queueSeq != nil && *queueSeq > 0 {
		return f.loadCard(ctx, `c.queue_seq=?`, *queueSeq)
	}
	return storedCard{}, false, nil
}

func (f *familyService) loadCard(ctx context.Context, where string, args ...any) (storedCard, bool, error) {
	var c storedCard
	var refID sql.NullString
	var sid sql.NullString
	q := `SELECT c.id, c.msg_id, m.conv_id, c.child_person_id, p.ref, c.kind, c.ref_kind, c.ref_id, c.queue_seq, c.state, c.payload
		FROM fam_card c
		JOIN chat_msg m ON m.id=c.msg_id
		JOIN chat_person p ON p.id=c.child_person_id
		WHERE ` + where + ` LIMIT 1`
	err := f.d.DB.QueryRowContext(ctx, q, args...).Scan(
		&c.ID, &c.MsgID, &c.ConvID, &c.ChildPersonID, &sid, &c.Kind, &c.RefKind, &refID, &c.QueueSeq, &c.State, &c.PayloadRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return storedCard{}, false, nil
	}
	if err != nil {
		return storedCard{}, false, err
	}
	c.RefID = refID.String
	c.ChildSid = sid.String
	return c, true, nil
}

type decideReq struct {
	Action  string `json:"action"`
	Minutes *int   `json:"minutes"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Reason  string `json:"reason"`
}

func (f *familyService) handleDecide(w http.ResponseWriter, r *http.Request) {
	p, ok := f.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleAdmin {
		writeFamErr(w, http.StatusForbidden, "forbidden")
		return
	}
	cardID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || cardID <= 0 {
		writeFamErr(w, http.StatusNotFound, "not_found")
		return
	}
	var req decideReq
	if !decodeSmallJSON(w, r, &req) {
		return
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.Reason = cleanLine(req.Reason, 200)
	req.Start = strings.TrimSpace(req.Start)
	req.End = strings.TrimSpace(req.End)

	ctx := r.Context()
	card, found, err := f.loadCard(ctx, `c.id=?`, cardID)
	if err != nil {
		writeFamErr(w, http.StatusInternalServerError, "server")
		return
	}
	if !found {
		writeFamErr(w, http.StatusNotFound, "not_found")
		return
	}

	if card.RefKind == "link" {
		if f.linkHTTP != nil {
			f.linkHTTP(w, r, card.ID, req.Action, req.Reason)
			return
		}
		if f.linkDecide == nil {
			writeFamErr(w, http.StatusNotImplemented, "unsupported_card")
			return
		}
		view, status, code, err := f.linkDecide(ctx, card.ID, card.RefID, req.Action)
		if err != nil {
			writeFamErr(w, status, code)
			return
		}
		writeFamJSON(w, http.StatusOK, map[string]any{"card": view})
		return
	}

	if !f.pcOnline() {
		writeFamErr(w, http.StatusServiceUnavailable, "pc_offline")
		return
	}
	if card.State == "queued" || card.RefID == "" {
		writeFamErr(w, http.StatusConflict, "card_queued")
		return
	}

	pcPath, pcBody, errCode := buildResolveRequest(card, req)
	if errCode != "" {
		writeFamErr(w, http.StatusBadRequest, errCode)
		return
	}
	res, err := f.d.Tunnel.Forward(ctx, app.Req{
		Method:   http.MethodPost,
		Path:     pcPath,
		Headers:  map[string]string{"content-type": "application/json"},
		Body:     pcBody,
		Identity: app.Identity{Role: RoleAdmin},
	})
	if err != nil {
		switch {
		case errors.Is(err, tunnel.ErrOffline):
			writeFamErr(w, http.StatusServiceUnavailable, "pc_offline")
		case errors.Is(err, tunnel.ErrTimeout):
			writeFamErr(w, http.StatusGatewayTimeout, "pc_timeout")
		default:
			writeFamErr(w, http.StatusBadGateway, "bad_gateway")
		}
		return
	}

	if res.Status == http.StatusConflict {
		view := f.syncAlreadyResolved(ctx, card.ID, res.Body)
		writeFamJSON(w, http.StatusConflict, map[string]any{
			"code":  "already_resolved",
			"state": view.State,
			"card":  view,
		})
		return
	}
	if res.Status >= 400 {
		writeForwardError(w, res)
		return
	}

	view := f.applyDecideResult(ctx, card.ID, req)
	writeFamJSON(w, http.StatusOK, map[string]any{"card": view})
}

func buildResolveRequest(card storedCard, req decideReq) (string, []byte, string) {
	payload := map[string]any{}
	if card.PayloadRaw != "" {
		_ = json.Unmarshal([]byte(card.PayloadRaw), &payload)
	}
	switch card.RefKind {
	case "grace":
		if req.Action != "approve" && req.Action != "decline" && req.Action != "partial" {
			return "", nil, "bad_action"
		}
		reqID, err := strconv.Atoi(strings.TrimPrefix(card.RefID, "req-"))
		if err != nil || reqID <= 0 {
			return "", nil, "bad_card"
		}
		pcAction := req.Action
		if pcAction == "partial" {
			pcAction = "approve"
		}
		out := map[string]any{
			"requestId": reqID,
			"action":    pcAction,
		}
		if pcAction == "approve" {
			mins := 0
			if req.Minutes != nil && *req.Minutes > 0 {
				mins = *req.Minutes
			} else if asked, ok := numberFromAny(payload["minutes"]); ok && asked > 0 {
				mins = asked
			}
			if mins > 0 {
				out["minutes"] = mins
			} else if card.Kind == "extra_time" {
				return "", nil, "bad_minutes"
			}
			if req.Start != "" {
				out["start"] = req.Start
			}
			if req.End != "" {
				out["end"] = req.End
			}
		} else if req.Reason != "" {
			out["reason"] = req.Reason
		}
		b, _ := json.Marshal(out)
		return "/api/admin/resolve-request", b, ""

	case "turn":
		if req.Action != "approve" && req.Action != "decline" && req.Action != "partial" && req.Action != "release" {
			return "", nil, "bad_action"
		}
		reqID, err := strconv.Atoi(strings.TrimPrefix(card.RefID, "turn-"))
		if err != nil || reqID <= 0 {
			return "", nil, "bad_card"
		}
		pcAction := req.Action
		if pcAction == "partial" {
			pcAction = "approve"
		}
		out := map[string]any{
			"requestId": reqID,
			"action":    pcAction,
		}
		if req.Minutes != nil {
			out["minutes"] = *req.Minutes
		}
		if req.Reason != "" {
			out["reason"] = req.Reason
		}
		b, _ := json.Marshal(out)
		return "/api/admin/turn/resolve", b, ""
	default:
		return "", nil, "bad_card"
	}
}

func (f *familyService) syncAlreadyResolved(ctx context.Context, cardID int64, body []byte) CardView {
	f.cardsMu.Lock()
	defer f.cardsMu.Unlock()

	cur, found, err := f.loadCard(ctx, `c.id=?`, cardID)
	if err != nil || !found {
		return CardView{CardID: cardID}
	}
	if isFinalCardState(cur.State) {
		return cur.view()
	}
	var pcRes struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(body, &pcRes)
	var mapped string
	switch strings.ToUpper(pcRes.Status) {
	case "APPROVED":
		mapped = "approved"
	case "DECLINED":
		mapped = "declined"
	case "CANCELLED":
		mapped = "cancelled"
	default:
		return cur.view()
	}
	_, _ = f.d.DB.ExecContext(ctx, `UPDATE fam_card SET state=?, updated_at=? WHERE id=?`, mapped, f.now().Unix(), cur.ID)
	cur.State = mapped
	view := cur.view()
	f.syncCardMessagePayloadLocked(ctx, cur.MsgID, view)
	f.broadcastCard(cur.ConvID, cur.MsgID, view)
	return view
}

func (f *familyService) applyDecideResult(ctx context.Context, cardID int64, req decideReq) CardView {
	f.cardsMu.Lock()
	defer f.cardsMu.Unlock()

	cur, found, err := f.loadCard(ctx, `c.id=?`, cardID)
	if err != nil || !found {
		return CardView{CardID: cardID}
	}
	if isFinalCardState(cur.State) {
		return cur.view()
	}
	merged := map[string]any{}
	if cur.PayloadRaw != "" {
		_ = json.Unmarshal([]byte(cur.PayloadRaw), &merged)
	}
	var nextState string
	switch req.Action {
	case "decline":
		nextState = "declined"
		if req.Reason != "" {
			merged["declineReason"] = req.Reason
		}
	case "release":
		nextState = "approved"
	default:
		nextState = "approved"
		asked, hasAsked := numberFromAny(merged["minutes"])
		if req.Action == "partial" {
			nextState = "partial"
		} else if req.Minutes != nil && hasAsked && *req.Minutes < asked {
			nextState = "partial"
		}
		if req.Minutes != nil && *req.Minutes > 0 {
			merged["decidedMinutes"] = *req.Minutes
		} else if hasAsked && asked > 0 {
			merged["decidedMinutes"] = asked
		}
		if req.Start != "" {
			if prev, _ := merged["start"].(string); prev != "" && prev != req.Start {
				nextState = "partial"
			}
			merged["start"] = req.Start
		}
		if req.End != "" {
			if prev, _ := merged["end"].(string); prev != "" && prev != req.End {
				nextState = "partial"
			}
			merged["end"] = req.End
		}
	}
	payloadBytes, _ := json.Marshal(merged)
	nextPayload := string(payloadBytes)
	_, _ = f.d.DB.ExecContext(ctx, `UPDATE fam_card SET state=?, payload=?, updated_at=? WHERE id=?`,
		nextState, nextPayload, f.now().Unix(), cur.ID)
	cur.State = nextState
	cur.PayloadRaw = nextPayload
	view := cur.view()
	f.syncCardMessagePayloadLocked(ctx, cur.MsgID, view)
	f.broadcastCard(cur.ConvID, cur.MsgID, view)
	return view
}

func (f *familyService) onPurge(msgIDs []int64) {
	if len(msgIDs) > 0 {
		marks := strings.Repeat(",?", len(msgIDs))[1:]
		args := make([]any, len(msgIDs))
		for i, id := range msgIDs {
			args[i] = id
		}
		_, _ = f.d.DB.Exec(
			`DELETE FROM fam_card WHERE msg_id IN (`+marks+`) AND state IN ('approved','partial','declined','cancelled','expired','dropped')`,
			args...,
		)
	}
	cutoff := f.now().Add(-dedupeTTL).Unix()
	_, _ = f.d.DB.Exec(`DELETE FROM fam_ask_dedupe WHERE created_at < ?`, cutoff)
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if v != nil {
			out[k] = v
		}
	}
	return out
}

func writeForwardError(w http.ResponseWriter, res app.Res) {
	if len(res.Body) > 0 && json.Valid(res.Body) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(res.Status)
		_, _ = w.Write(res.Body)
		return
	}
	writeFamErr(w, res.Status, "pc_error")
}
