package family

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

type actionReq struct {
	ChildSid string `json:"childSid"`
	Action   string `json:"action"`
	Minutes  int    `json:"minutes"`
	Text     string `json:"text"`
	Urgent   bool   `json:"urgent"`
}

type pcChildInfo struct {
	UserID    int
	Username  string
	SessionID int
}

func (f *familyService) handleActions(w http.ResponseWriter, r *http.Request) {
	p, ok := f.core.Who(w, r)
	if !ok {
		return
	}
	if p.Role != RoleAdmin {
		writeFamErr(w, http.StatusForbidden, "forbidden")
		return
	}
	var req actionReq
	if !decodeSmallJSON(w, r, &req) {
		return
	}
	req.ChildSid = strings.TrimSpace(req.ChildSid)
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	if req.ChildSid == "" {
		writeFamErr(w, http.StatusBadRequest, "bad_child")
		return
	}
	switch req.Action {
	case "grant", "take", "lock", "message":
	default:
		writeFamErr(w, http.StatusBadRequest, "bad_action")
		return
	}
	if !f.pcOnline() {
		writeFamErr(w, http.StatusServiceUnavailable, "pc_offline")
		return
	}

	ctx := r.Context()
	childPersonID, childName, err := f.childPersonBySid(ctx, req.ChildSid)
	if err != nil {
		writeFamErr(w, http.StatusNotFound, "unknown_child")
		return
	}
	// Prefer the name from the latest PC snapshot if available.
	if snap, found, err := f.latestSnapshot(ctx); err == nil && found {
		for _, c := range snap.Children {
			if c.Sid == req.ChildSid && c.Name != "" {
				childName = c.Name
				break
			}
		}
	}
	convID, err := f.childDirectConv(ctx, childPersonID)
	if err != nil {
		writeFamErr(w, http.StatusInternalServerError, "server")
		return
	}

	var pcPath string
	var pcBody []byte
	var sysLine string

	switch req.Action {
	case "grant", "take":
		if req.Minutes <= 0 || req.Minutes > 1440 {
			writeFamErr(w, http.StatusBadRequest, "bad_minutes")
			return
		}
		info, status, code := f.lookupPCChild(ctx, req.ChildSid, childName)
		if code != "" {
			writeFamErr(w, status, code)
			return
		}
		mins := req.Minutes
		if req.Action == "take" {
			mins = -req.Minutes
			sysLine = fmt.Sprintf("-%d menit dari %s", req.Minutes, childName)
		} else {
			sysLine = fmt.Sprintf("+%d menit untuk %s", req.Minutes, childName)
		}
		pcPath = "/api/admin/grant"
		pcBody, _ = json.Marshal(map[string]any{
			"userId":  info.UserID,
			"minutes": mins,
		})

	case "lock":
		info, status, code := f.lookupPCChild(ctx, req.ChildSid, childName)
		if code != "" {
			writeFamErr(w, status, code)
			return
		}
		if info.SessionID <= 0 {
			writeFamErr(w, http.StatusConflict, "not_signed_in")
			return
		}
		pcPath = "/api/admin/lock-session"
		payload := map[string]any{
			"sessionId": info.SessionID,
		}
		if msg := cleanLine(req.Text, 200); msg != "" {
			payload["message"] = msg
		}
		pcBody, _ = json.Marshal(payload)
		sysLine = fmt.Sprintf("Layar %s dikunci", childName)

	case "message":
		text := cleanLine(req.Text, 500)
		if text == "" {
			writeFamErr(w, http.StatusBadRequest, "bad_text")
			return
		}
		urgency := "NORMAL"
		if req.Urgent {
			urgency = "URGENT"
		}
		pcPath = "/api/admin/prompt/send"
		pcBody, _ = json.Marshal(map[string]any{
			"username": childName,
			"message":  text,
			"urgency":  urgency,
		})
		sysLine = cleanLine(fmt.Sprintf("Pesan ke %s: %s", childName, text), chat.DefaultLimits().MessageChars)
	}

	res, err := f.d.Tunnel.Forward(ctx, app.Req{
		Method:   http.MethodPost,
		Path:     pcPath,
		Headers:  map[string]string{"content-type": "application/json"},
		Body:     pcBody,
		Identity: app.Identity{Role: RoleAdmin},
	})
	if err != nil {
		writeTunnelForwardErr(w, err)
		return
	}
	if res.Status >= 400 {
		writeForwardError(w, res)
		return
	}

	msg, err := f.core.PostSystem(ctx, convID, "system", sysLine, nil)
	if err != nil {
		writeFamErr(w, http.StatusInternalServerError, "server")
		return
	}
	writeFamJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"msg": f.core.View(p, msg),
	})
}

func (f *familyService) lookupPCChild(ctx context.Context, childSid, childName string) (pcChildInfo, int, string) {
	res, err := f.d.Tunnel.Forward(ctx, app.Req{
		Method:   http.MethodGet,
		Path:     "/api/admin/dashboard",
		Identity: app.Identity{Role: RoleAdmin},
	})
	if err != nil {
		switch {
		case errors.Is(err, tunnel.ErrOffline):
			return pcChildInfo{}, http.StatusServiceUnavailable, "pc_offline"
		case errors.Is(err, tunnel.ErrTimeout):
			return pcChildInfo{}, http.StatusGatewayTimeout, "pc_timeout"
		default:
			return pcChildInfo{}, http.StatusBadGateway, "bad_gateway"
		}
	}
	if res.Status >= 400 {
		return pcChildInfo{}, res.Status, "pc_error"
	}
	var dash struct {
		Children []struct {
			UserID   int    `json:"userId"`
			Username string `json:"username"`
			Sid      string `json:"sid"`
			Session  *struct {
				SessionID int `json:"sessionId"`
			} `json:"session"`
		} `json:"children"`
		Sessions []struct {
			SessionID int    `json:"sessionId"`
			UserID    int    `json:"userId"`
			Username  string `json:"username"`
		} `json:"sessions"`
	}
	if json.Unmarshal(res.Body, &dash) != nil {
		return pcChildInfo{}, http.StatusBadGateway, "bad_gateway"
	}
	for _, c := range dash.Children {
		if (c.Sid != "" && c.Sid == childSid) || strings.EqualFold(c.Username, childName) {
			info := pcChildInfo{UserID: c.UserID, Username: c.Username}
			if c.Session != nil {
				info.SessionID = c.Session.SessionID
			}
			if info.SessionID <= 0 {
				for _, s := range dash.Sessions {
					if s.UserID == c.UserID || strings.EqualFold(s.Username, c.Username) {
						info.SessionID = s.SessionID
						break
					}
				}
			}
			return info, 0, ""
		}
	}
	return pcChildInfo{}, http.StatusNotFound, "unknown_child"
}

func writeTunnelForwardErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, tunnel.ErrOffline):
		writeFamErr(w, http.StatusServiceUnavailable, "pc_offline")
	case errors.Is(err, tunnel.ErrTimeout):
		writeFamErr(w, http.StatusGatewayTimeout, "pc_timeout")
	default:
		writeFamErr(w, http.StatusBadGateway, "bad_gateway")
	}
}

func (f *familyService) childUnreadCount(ctx context.Context, personID int64) int {
	var total int
	_ = f.d.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM((
		SELECT COUNT(*) FROM chat_msg msg
		WHERE msg.conv_id = m.conv_id
		  AND msg.id > m.since_msg_id
		  AND msg.id > m.last_read_id
		  AND msg.deleted_at IS NULL
		  AND COALESCE(msg.sender_id, 0) <> m.person_id
	)), 0)
	FROM chat_member m
	WHERE m.person_id = ? AND m.mode = 'participant'`, personID).Scan(&total)
	return total
}

func (f *familyService) onRead(personID, _ int64, _ int64) {
	var role string
	var ref sql.NullString
	var disabled sql.NullInt64
	if err := f.d.DB.QueryRow(`SELECT role, ref, disabled_at FROM chat_person WHERE id=?`, personID).Scan(&role, &ref, &disabled); err != nil {
		return
	}
	if role != RoleChild || !ref.Valid || ref.String == "" || disabled.Valid {
		return
	}
	count := f.childUnreadCount(context.Background(), personID)
	f.notifyUnread(ref.String, count)
}

func (f *familyService) onMessage(m chat.Message) {
	if m.DeletedAt != 0 {
		return
	}
	rows, err := f.d.DB.Query(`SELECT p.id, p.ref FROM chat_member m
		JOIN chat_person p ON p.id=m.person_id
		WHERE m.conv_id=? AND m.mode='participant' AND m.person_id<>?
		  AND p.role=? AND p.ref IS NOT NULL AND p.disabled_at IS NULL`,
		m.ConvID, m.SenderID, RoleChild)
	if err != nil {
		return
	}
	type target struct {
		id  int64
		sid string
	}
	var list []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.id, &t.sid) == nil && t.sid != "" {
			list = append(list, t)
		}
	}
	rows.Close()
	for _, t := range list {
		count := f.childUnreadCount(context.Background(), t.id)
		f.notifyUnread(t.sid, count)
	}
}

func (f *familyService) notifyUnread(childSid string, count int) {
	if f.d.Tunnel == nil || !f.d.Tunnel.Online() || childSid == "" {
		return
	}
	tun := f.d.Tunnel
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tun.Notify(ctx, "fam.unread", UnreadArgs{ChildSid: childSid, Count: count})
	}()
}
