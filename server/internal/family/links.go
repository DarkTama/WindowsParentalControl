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
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/devices"
)

const adminCreateLinkTTL = 10 * time.Minute

type linksService struct {
	d    app.Deps
	core *chat.Core
}

func registerLinks(mux *http.ServeMux, d app.Deps, core *chat.Core) *linksService {
	ensureLinkKinds()
	ls := &linksService{d: d, core: core}
	if devices.Default != nil {
		devices.Default.OnCredentialGone = core.CredentialGone
		devices.Default.OnPending = ls.onDevicePending
		devices.Default.OnApproved = func(ctx context.Context, deviceID string) {
			ls.syncLinkCardState(ctx, deviceID, "approved", "")
		}
		devices.Default.OnRevoked = func(ctx context.Context, deviceID string) {
			ls.syncLinkCardState(ctx, deviceID, "declined", "")
		}
		devices.Default.OnPendingExpired = func(ctx context.Context, deviceID string) {
			ls.syncLinkCardState(ctx, deviceID, "expired", "")
		}
		devices.Default.OnDeclined = func(ctx context.Context, deviceID, reason string) {
			ls.syncLinkCardState(ctx, deviceID, "declined", reason)
		}
		devices.Default.OnSuperseded = func(ctx context.Context, deviceID string) {
			ls.syncLinkCardState(ctx, deviceID, "superseded", "")
		}
	}
	auth.OnCredentialGone = core.CredentialGone

	mux.HandleFunc("POST /api/vps/link/admin-create", ls.handleAdminCreate)
	return ls
}

func ensureLinkKinds() {
	if _, ok := chat.LookupKind("card"); !ok {
		chat.RegisterKind("card", chat.Kind{
			Validate: func(_ string, payload json.RawMessage) error {
				if len(payload) == 0 || !json.Valid(payload) {
					return errors.New("bad card payload")
				}
				return nil
			},
			PushText: func(m chat.Message) string {
				if strings.TrimSpace(m.Body) != "" {
					return m.Body
				}
				return "Permintaan baru"
			},
		})
	}
	if _, ok := chat.LookupKind("system"); !ok {
		chat.RegisterKind("system", chat.Kind{
			Validate: func(body string, _ json.RawMessage) error {
				if strings.TrimSpace(body) == "" {
					return errors.New("empty system message")
				}
				return nil
			},
			PushText: func(m chat.Message) string { return m.Body },
		})
	}
}

type linkCardPayload struct {
	CardID        int64  `json:"cardId"`
	Kind          string `json:"kind"`
	State         string `json:"state"`
	DeviceID      string `json:"deviceId"`
	DeviceName    string `json:"deviceName"`
	OldDeviceName string `json:"oldDeviceName,omitempty"`
	ChildSid      string `json:"childSid"`
	ChildName     string `json:"childName"`
	ReplacesOld   bool   `json:"replacesOld"`
	DeclineReason string `json:"declineReason,omitempty"`
	LinkedAt      int64  `json:"linkedAt,omitempty"` // unix seconds the phone was scanned
}

func (ls *linksService) onDevicePending(ctx context.Context, ev devices.PendingEvent) {
	if ls.core == nil || ls.d.DB == nil {
		return
	}
	var adminID int64
	if err := ls.d.DB.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref IS NULL ORDER BY id LIMIT 1`, RoleAdmin).Scan(&adminID); err != nil || adminID <= 0 {
		return
	}
	childID := ev.PersonID
	if childID <= 0 {
		if err := ls.d.DB.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref=? AND disabled_at IS NULL`, RoleChild, ev.ChildSid).Scan(&childID); err != nil || childID <= 0 {
			return
		}
	}
	convID, err := ls.core.EnsureDirect(ctx, adminID, childID)
	if err != nil {
		return
	}
	body := "Permintaan hubungkan HP: " + ev.DeviceName
	if ev.ReplacesOld {
		body = "Permintaan ganti HP: " + ev.DeviceName
	}
	payload := linkCardPayload{
		Kind:          "link",
		State:         "pending",
		DeviceID:      ev.DeviceID,
		DeviceName:    ev.DeviceName,
		OldDeviceName: ev.OldDeviceName,
		ChildSid:      ev.ChildSid,
		ChildName:     ev.ChildName,
		ReplacesOld:   ev.ReplacesOld,
	}
	now := nowOf(ls.d).Unix()
	payload.LinkedAt = ev.CreatedAt
	if payload.LinkedAt <= 0 {
		payload.LinkedAt = now
	}
	raw, _ := json.Marshal(payload)

	tx, err := ls.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()

	var existing int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM fam_card WHERE ref_kind='link' AND ref_id=?`, ev.DeviceID).Scan(&existing); err == nil {
		return
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO chat_msg(conv_id, sender_id, kind, body, payload, created_at) VALUES(?, NULL, 'card', ?, ?, ?)`,
		convID, body, string(raw), now)
	if err != nil {
		return
	}
	msgID, err := res.LastInsertId()
	if err != nil {
		return
	}
	cres, err := tx.ExecContext(ctx, `INSERT INTO fam_card(msg_id, child_person_id, kind, ref_kind, ref_id, state, payload, created_at, updated_at)
		VALUES(?,?, 'link', 'link', ?, 'pending', ?, ?, ?)`, msgID, childID, ev.DeviceID, string(raw), now, now)
	if err != nil {
		return
	}
	cardID, err := cres.LastInsertId()
	if err != nil {
		return
	}
	payload.CardID = cardID
	finalRaw, _ := json.Marshal(payload)
	if _, err := tx.ExecContext(ctx, `UPDATE fam_card SET payload=? WHERE id=?`, string(finalRaw), cardID); err != nil {
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chat_msg SET payload=? WHERE id=?`, string(finalRaw), msgID); err != nil {
		return
	}
	if err := tx.Commit(); err != nil {
		return
	}

	msg := chat.Message{
		ID:        msgID,
		ConvID:    convID,
		Kind:      "card",
		Body:      body,
		Payload:   finalRaw,
		CreatedAt: now,
	}
	ls.core.FireMessage(msg)
	if ls.core.Notifier() == nil && ls.core.Env().Pusher != nil {
		ls.core.Env().Pusher.Notify(ctx, adminID, chat.PushMessage{
			Title:  ev.ChildName,
			Body:   body,
			Tag:    fmt.Sprintf("conv-%d", convID),
			URL:    fmt.Sprintf("/?conv=%d", convID),
			ConvID: convID,
			MsgID:  msgID,
			Urgent: true,
		})
	}
}

func (ls *linksService) syncLinkCardState(ctx context.Context, deviceID, state, reason string) {
	if ls.d.DB == nil || deviceID == "" {
		return
	}
	var cardID, msgID int64
	var curState, raw string
	err := ls.d.DB.QueryRowContext(ctx, `SELECT id, msg_id, state, payload FROM fam_card WHERE ref_kind='link' AND ref_id=?`, deviceID).
		Scan(&cardID, &msgID, &curState, &raw)
	if err != nil || curState != "pending" {
		return
	}
	var p linkCardPayload
	if json.Unmarshal([]byte(raw), &p) == nil {
		p.CardID = cardID
		p.State = state
		if reason != "" {
			p.DeclineReason = reason
		}
		if b, err := json.Marshal(p); err == nil {
			raw = string(b)
		}
	}
	now := nowOf(ls.d).Unix()
	tx, err := ls.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE fam_card SET state=?, payload=?, updated_at=? WHERE id=? AND state='pending'`, state, raw, now, cardID); err != nil {
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chat_msg SET payload=? WHERE id=?`, raw, msgID); err != nil {
		return
	}
	_ = tx.Commit()
}

func (ls *linksService) handleAdminCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := ls.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleAdmin {
		failJSON(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		ChildSid string `json:"childSid"`
	}
	if !decodeJSON(w, r, &req) || strings.TrimSpace(req.ChildSid) == "" {
		failJSON(w, http.StatusBadRequest, devices.CodeBadArgs)
		return
	}
	if devices.Default == nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	var pcID string
	err := ls.d.DB.QueryRowContext(r.Context(), `SELECT pc_id FROM children WHERE sid=? ORDER BY pc_id LIMIT 1`, req.ChildSid).Scan(&pcID)
	if errors.Is(err, sql.ErrNoRows) {
		failJSON(w, http.StatusNotFound, devices.CodeNotFound)
		return
	}
	if err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	res, err := devices.Default.CreateLink(r.Context(), pcID, req.ChildSid, "", false, adminCreateLinkTTL)
	if err != nil {
		var de *devices.Error
		if errors.As(err, &de) {
			switch de.Code {
			case devices.CodeLinkRate:
				failJSON(w, http.StatusTooManyRequests, de.Code)
			case devices.CodeDeviceCap:
				failJSON(w, http.StatusConflict, de.Code)
			case devices.CodeBadArgs:
				failJSON(w, http.StatusBadRequest, de.Code)
			default:
				failJSON(w, http.StatusInternalServerError, "server")
			}
			return
		}
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (ls *linksService) handleCardDecide(w http.ResponseWriter, r *http.Request) {
	p, ok := ls.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleAdmin {
		failJSON(w, http.StatusForbidden, "forbidden")
		return
	}
	cardID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || cardID <= 0 {
		failJSON(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ls.decideLinkCardHTTP(w, r, cardID, req.Action, req.Reason)
}

// decideLinkCardHTTP handles POST /api/fam/card/{id}/decide for link cards.
// Kept separate from the route handler so Task 9's cards.go can delegate
// kind=="link" cards directly once merged.
func (ls *linksService) decideLinkCardHTTP(w http.ResponseWriter, r *http.Request, cardID int64, action, reason string) {
	ctx := r.Context()
	var msgID, childPersonID int64
	var kind, refID, state, raw string
	err := ls.d.DB.QueryRowContext(ctx, `SELECT msg_id, child_person_id, kind, COALESCE(ref_id,''), state, payload FROM fam_card WHERE id=?`, cardID).
		Scan(&msgID, &childPersonID, &kind, &refID, &state, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		failJSON(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}
	if kind != "link" {
		failJSON(w, http.StatusBadRequest, "unsupported_card_kind")
		return
	}
	if state != "pending" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"code":  "already_resolved",
			"state": state,
			"card":  json.RawMessage(raw),
		})
		return
	}
	if devices.Default == nil {
		failJSON(w, http.StatusInternalServerError, "server")
		return
	}

	var p linkCardPayload
	_ = json.Unmarshal([]byte(raw), &p)
	p.CardID = cardID

	var newState, sysBody string
	switch action {
	case "approve":
		if err := devices.Default.Approve(ctx, refID); err != nil {
			var de *devices.Error
			if errors.As(err, &de) && de.Code == devices.CodeNotFound {
				failJSON(w, http.StatusConflict, "already_resolved")
				return
			}
			failJSON(w, http.StatusInternalServerError, "server")
			return
		}
		newState = "approved"
		reason = ""
		if p.ReplacesOld {
			sysBody = "HP diganti ke " + p.DeviceName
		} else {
			sysBody = "HP baru disetujui: " + p.DeviceName
		}
	case "decline", "reject":
		reason = strings.TrimSpace(reason)
		if r := []rune(reason); len(r) > devices.MaxDeclineReason {
			reason = strings.TrimSpace(string(r[:devices.MaxDeclineReason]))
		}
		if err := devices.Default.Decline(ctx, refID, reason); err != nil {
			var de *devices.Error
			if !errors.As(err, &de) || de.Code != devices.CodeNotFound {
				failJSON(w, http.StatusInternalServerError, "server")
				return
			}
		}
		newState = "declined"
		sysBody = "Permintaan HP ditolak: " + p.DeviceName
	default:
		failJSON(w, http.StatusBadRequest, "bad_action")
		return
	}

	ls.syncLinkCardState(ctx, refID, newState, reason)
	p.State = newState
	if reason != "" {
		p.DeclineReason = reason
	}
	updatedRaw, _ := json.Marshal(p)

	var convID int64
	if err := ls.d.DB.QueryRowContext(ctx, `SELECT conv_id FROM chat_msg WHERE id=?`, msgID).Scan(&convID); err == nil && convID > 0 {
		_, _ = ls.core.PostSystem(ctx, convID, "system", sysBody, nil)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"state": newState,
		"card":  json.RawMessage(updatedRaw),
	})
}

func nowOf(d app.Deps) time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func failJSON(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"code": code})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		failJSON(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}
