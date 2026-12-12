package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"unicode/utf8"
)

// DeleteAware is an optional extra of a Policy. When a delete is accepted,
// KeepOriginal says whether the removed text is kept in payload.original
// (shown only where ShowOriginal says so) until retention removes the row.
type DeleteAware interface {
	KeepOriginal(p Principal, msg Message) bool
	ShowOriginal(p Principal, msg Message) bool
}

var (
	userKindMu sync.RWMutex
	userKinds  = map[string]bool{"text": true, "image": true}
)

// AllowUserKind lets clients post a registered kind through the REST route.
// Kinds the server alone creates (cards, system lines) are not allowed.
func AllowUserKind(name string) {
	userKindMu.Lock()
	userKinds[name] = true
	userKindMu.Unlock()
}

func userKind(name string) bool {
	userKindMu.RLock()
	defer userKindMu.RUnlock()
	return userKinds[name]
}

var msgClientIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// MsgView is a message as the REST API shows it.
type MsgView struct {
	ID        int64           `json:"id"`
	Conv      int64           `json:"conv"`
	Sender    int64           `json:"sender"` // 0: system
	Kind      string          `json:"kind"`
	Body      string          `json:"body"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	ReplyTo   int64           `json:"replyTo,omitempty"`
	ImageID   string          `json:"imageId,omitempty"`
	ClientID  string          `json:"clientId,omitempty"` // only on the sender's own messages
	CreatedAt int64           `json:"createdAt"`
	Deleted   bool            `json:"deleted,omitempty"`
	DeletedAt int64           `json:"deletedAt,omitempty"`
	DeletedBy int64           `json:"deletedBy,omitempty"`
	Original  string          `json:"original,omitempty"`
}

const msgCols = `id, conv_id, sender_id, kind, body, payload, reply_to, image_id, client_id, created_at, deleted_at, deleted_by`

type rowScanner interface{ Scan(...any) error }

func scanMsg(s rowScanner) (Message, error) {
	var m Message
	var sender, reply, delAt, delBy sql.NullInt64
	var payload, image, client sql.NullString
	if err := s.Scan(&m.ID, &m.ConvID, &sender, &m.Kind, &m.Body, &payload, &reply, &image, &client, &m.CreatedAt, &delAt, &delBy); err != nil {
		return m, err
	}
	m.SenderID, m.ReplyTo, m.DeletedAt, m.DeletedBy = sender.Int64, reply.Int64, delAt.Int64, delBy.Int64
	if payload.Valid {
		m.Payload = json.RawMessage(payload.String)
	}
	m.ImageID, m.ClientID = image.String, client.String
	return m, nil
}

// View renders a message for the caller. A deleted message loses its text,
// payload and image; the policy may show the kept original.
func (c *Core) View(p Principal, m Message) MsgView {
	v := MsgView{ID: m.ID, Conv: m.ConvID, Sender: m.SenderID, Kind: m.Kind, CreatedAt: m.CreatedAt, ReplyTo: m.ReplyTo}
	if m.ClientID != "" && m.SenderID == p.PersonID {
		v.ClientID = m.ClientID
	}
	if m.DeletedAt != 0 {
		v.Deleted, v.DeletedAt, v.DeletedBy = true, m.DeletedAt, m.DeletedBy
		if da, ok := c.env.Policy.(DeleteAware); ok && da.ShowOriginal(p, m) && len(m.Payload) > 0 {
			var o struct {
				Original string `json:"original"`
			}
			if json.Unmarshal(m.Payload, &o) == nil {
				v.Original = o.Original
			}
		}
		return v
	}
	v.Body, v.Payload, v.ImageID = m.Body, m.Payload, m.ImageID
	return v
}

// Message loads one message.
func (c *Core) Message(ctx context.Context, id int64) (Message, error) {
	return scanMsg(c.env.DB.QueryRowContext(ctx, `SELECT `+msgCols+` FROM chat_msg WHERE id=?`, id))
}

// insertMessage stores m once per (sender, client id) and reports whether this
// call created it. A repeat returns the stored row. Hooks and push run only
// for the call that created the row, after commit.
func (c *Core) insertMessage(ctx context.Context, m Message) (Message, bool, error) {
	tx, err := c.env.DB.BeginTx(ctx, nil)
	if err != nil {
		return m, false, err
	}
	defer tx.Rollback()
	if m.SenderID > 0 && m.ClientID != "" {
		old, err := scanMsg(tx.QueryRowContext(ctx, `SELECT `+msgCols+` FROM chat_msg WHERE sender_id=? AND client_id=?`, m.SenderID, m.ClientID))
		if err == nil {
			return old, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return m, false, err
		}
	}
	var sender, reply, client, image, payload any
	if m.SenderID > 0 {
		sender = m.SenderID
	}
	if m.ReplyTo > 0 {
		reply = m.ReplyTo
	}
	if m.ClientID != "" {
		client = m.ClientID
	}
	if m.ImageID != "" {
		image = m.ImageID
	}
	if len(m.Payload) > 0 {
		payload = string(m.Payload)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO chat_msg(conv_id, sender_id, kind, body, payload, reply_to, image_id, client_id, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		m.ConvID, sender, m.Kind, m.Body, payload, reply, image, client, m.CreatedAt)
	if err != nil {
		return m, false, err
	}
	if m.ID, err = res.LastInsertId(); err != nil {
		return m, false, err
	}
	if err := tx.Commit(); err != nil {
		return m, false, err
	}
	return m, true, nil
}

// afterPost runs the hooks, then the push, for a message this call created.
func (c *Core) afterPost(ctx context.Context, m Message) {
	c.FireMessage(m)
	c.pushMessage(ctx, m)
}

func (c *Core) pushMessage(ctx context.Context, m Message) {
	// When EnablePush is active and Pusher is the Notifier itself, FireMessage
	// already ran Notifier.HandleMessage (with presence, quiet hours, and 10s
	// coalescing), so do not bypass it with an uncoalesced direct Notify.
	if c.env.Pusher == nil || (c.notifier != nil && c.env.Pusher == c.notifier) {
		return
	}
	rows, err := c.env.DB.QueryContext(ctx, `SELECT m.person_id FROM chat_member m JOIN chat_person p ON p.id=m.person_id
		WHERE m.conv_id=? AND m.person_id<>? AND m.closed_at IS NULL AND p.disabled_at IS NULL`, m.ConvID, m.SenderID)
	if err != nil {
		return
	}
	var to []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			to = append(to, id)
		}
	}
	rows.Close()
	title := ""
	if m.SenderID > 0 {
		_ = c.env.DB.QueryRowContext(ctx, `SELECT display_name FROM chat_person WHERE id=?`, m.SenderID).Scan(&title)
	}
	body := ""
	if k, ok := LookupKind(m.Kind); ok && k.PushText != nil {
		body = k.PushText(m)
	}
	pm := PushMessage{Title: title, Body: body, Tag: "conv-" + strconv.FormatInt(m.ConvID, 10),
		URL: "/?c=" + strconv.FormatInt(m.ConvID, 10), ConvID: m.ConvID, MsgID: m.ID}
	for _, id := range to {
		c.env.Pusher.Notify(ctx, id, pm)
	}
}

// PostSystem stores a message the server itself writes (a card, a system
// line). It skips the sender checks and the rate limit, but the kind must be
// registered and valid.
func (c *Core) PostSystem(ctx context.Context, convID int64, kind, body string, payload json.RawMessage) (Message, error) {
	k, ok := LookupKind(kind)
	if !ok {
		return Message{}, fmt.Errorf("chat: unknown kind %q", kind)
	}
	if k.Validate != nil {
		if err := k.Validate(body, payload); err != nil {
			return Message{}, err
		}
	}
	m, created, err := c.insertMessage(ctx, Message{ConvID: convID, Kind: kind, Body: body, Payload: payload, CreatedAt: c.env.Now().Unix()})
	if err == nil && created {
		c.afterPost(ctx, m)
	}
	return m, err
}

type sendReq struct {
	Conv     int64           `json:"conv"`
	ClientID string          `json:"clientId"`
	Kind     string          `json:"kind"`
	Body     string          `json:"body"`
	ReplyTo  int64           `json:"replyTo"`
	ImageID  string          `json:"imageId"`
	Payload  json.RawMessage `json:"payload"`
}

func (c *Core) handleSend(w http.ResponseWriter, r *http.Request) {
	p, ok := c.who(w, r)
	if !ok {
		return
	}
	if c.off(w) {
		return
	}
	var req sendReq
	if !decode(w, r, &req) {
		return
	}
	m, status, code, retryAfter := c.sendMessage(r.Context(), p, req)
	if code != "" {
		if retryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		}
		fail(w, status, code)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"msg": c.View(p, m)})
}

// sendMessage validates, stores and delivers one user message. Both REST and
// the WebSocket send frame call it so idempotency, permissions, limits and
// hooks behave identically.
func (c *Core) sendMessage(ctx context.Context, p Principal, req sendReq) (Message, int, string, int) {
	if req.Kind == "" {
		req.Kind = "text"
	}
	// Membership first: a conversation the caller cannot read does not exist for them.
	if !c.CanRead(ctx, p, req.Conv) {
		return Message{}, http.StatusNotFound, "not_found", 0
	}
	cv, err := c.Conv(ctx, req.Conv)
	if err != nil {
		return Message{}, http.StatusNotFound, "not_found", 0
	}
	mem, err := c.Member(ctx, req.Conv, p.PersonID)
	if err != nil || mem == nil {
		return Message{}, http.StatusNotFound, "not_found", 0
	}
	if !c.env.Policy.CanPost(p, cv, mem) {
		return Message{}, http.StatusForbidden, "forbidden", 0
	}
	if !msgClientIDRe.MatchString(req.ClientID) {
		return Message{}, http.StatusBadRequest, "bad_client_id", 0
	}
	kind, known := LookupKind(req.Kind)
	if !known || !userKind(req.Kind) {
		return Message{}, http.StatusBadRequest, "bad_kind", 0
	}
	if !utf8.ValidString(req.Body) || utf8.RuneCountInString(req.Body) > c.env.Limits.MessageChars {
		return Message{}, http.StatusBadRequest, "too_long", 0
	}
	if len(req.Payload) > 4096 || (len(req.Payload) > 0 && !json.Valid(req.Payload)) {
		return Message{}, http.StatusBadRequest, "bad_payload", 0
	}
	if kind.Validate != nil {
		if err := kind.Validate(req.Body, req.Payload); err != nil {
			return Message{}, http.StatusBadRequest, "bad_message", 0
		}
	}
	if req.Kind == "image" && req.ImageID == "" {
		return Message{}, http.StatusBadRequest, "image_required", 0
	}
	if req.ImageID != "" && req.Kind != "image" {
		return Message{}, http.StatusBadRequest, "bad_image", 0
	}
	// A retry returns the stored message without using up a rate-limit token.
	if old, err := scanMsg(c.env.DB.QueryRowContext(ctx, `SELECT `+msgCols+` FROM chat_msg WHERE sender_id=? AND client_id=?`, p.PersonID, req.ClientID)); err == nil {
		if old.ConvID != req.Conv {
			return Message{}, http.StatusConflict, "client_id_used", 0
		}
		return old, http.StatusOK, "", 0
	}
	reply := req.ReplyTo
	if reply > 0 {
		var rc int64
		switch err := c.env.DB.QueryRowContext(ctx, `SELECT conv_id FROM chat_msg WHERE id=?`, reply).Scan(&rc); {
		case errors.Is(err, sql.ErrNoRows):
			reply = 0 // already purged: send without the link
		case err != nil:
			return Message{}, http.StatusInternalServerError, "server", 0
		case rc != req.Conv:
			return Message{}, http.StatusBadRequest, "bad_reply", 0
		}
	}
	if ok, secs := c.checkMessageRate(p.PersonID); !ok {
		return Message{}, http.StatusTooManyRequests, "rate_limited", secs
	}
	// AttachImage is idempotent and uses its own statement, so it runs before the
	// insert transaction (the database has one connection).
	if req.ImageID != "" {
		if err := c.AttachImage(ctx, req.ImageID, req.Conv, p.PersonID); err != nil {
			if errors.Is(err, ErrImageNotAttachable) {
				return Message{}, http.StatusBadRequest, "bad_image", 0
			}
			return Message{}, http.StatusInternalServerError, "server", 0
		}
	}
	m, created, err := c.insertMessage(ctx, Message{
		ConvID: req.Conv, SenderID: p.PersonID, Kind: req.Kind, Body: req.Body, Payload: req.Payload,
		ReplyTo: reply, ImageID: req.ImageID, ClientID: req.ClientID, CreatedAt: c.env.Now().Unix(),
	})
	if err != nil {
		c.env.Log.Warn("chat send failed", "err", err)
		return Message{}, http.StatusInternalServerError, "server", 0
	}
	if created {
		c.afterPost(ctx, m)
	}
	return m, http.StatusOK, "", 0
}

func (c *Core) handleList(w http.ResponseWriter, r *http.Request) {
	p, ok := c.who(w, r)
	if !ok {
		return
	}
	if c.off(w) {
		return
	}
	q := r.URL.Query()
	conv, _ := strconv.ParseInt(q.Get("conv"), 10, 64)
	if !c.CanRead(r.Context(), p, conv) {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	mem, err := c.Member(r.Context(), conv, p.PersonID)
	if err != nil || mem == nil {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	limit := c.env.Limits.HistoryPage
	if limit <= 0 {
		limit = 50
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n < limit {
		limit = n
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
	var rows *sql.Rows
	newestFirst := false
	switch {
	case after > 0:
		rows, err = c.env.DB.QueryContext(r.Context(), `SELECT `+msgCols+` FROM chat_msg WHERE conv_id=? AND id>? AND id>? ORDER BY id ASC LIMIT ?`,
			conv, after, mem.SinceMsgID, limit+1)
	case before > 0:
		newestFirst = true
		rows, err = c.env.DB.QueryContext(r.Context(), `SELECT `+msgCols+` FROM chat_msg WHERE conv_id=? AND id<? AND id>? ORDER BY id DESC LIMIT ?`,
			conv, before, mem.SinceMsgID, limit+1)
	default:
		newestFirst = true
		rows, err = c.env.DB.QueryContext(r.Context(), `SELECT `+msgCols+` FROM chat_msg WHERE conv_id=? AND id>? ORDER BY id DESC LIMIT ?`,
			conv, mem.SinceMsgID, limit+1)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	var list []Message
	for rows.Next() {
		m, err := scanMsg(rows)
		if err != nil {
			rows.Close()
			fail(w, http.StatusInternalServerError, "server")
			return
		}
		list = append(list, m)
	}
	rows.Close()
	more := len(list) > limit
	if more {
		list = list[:limit]
	}
	if newestFirst {
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
			list[i], list[j] = list[j], list[i]
		}
	}
	out := make([]MsgView, 0, len(list))
	for _, m := range list {
		out = append(out, c.View(p, m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"msgs": out, "more": more})
}

func (c *Core) handleDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := c.who(w, r)
	if !ok {
		return
	}
	if c.off(w) {
		return
	}
	var req struct {
		MsgID int64 `json:"msgId"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	m, err := c.Message(ctx, req.MsgID)
	if err != nil || !c.CanRead(ctx, p, m.ConvID) {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	_, err = c.Conv(ctx, m.ConvID)
	if err != nil {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	mem, err := c.Member(ctx, m.ConvID, p.PersonID)
	if err != nil || mem == nil {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	now := c.env.Now().Unix()
	if !c.env.Policy.CanDelete(p, m, mem, now) {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}
	var keep any
	if da, ok := c.env.Policy.(DeleteAware); ok && da.KeepOriginal(p, m) && m.Body != "" {
		b, _ := json.Marshal(map[string]string{"original": m.Body})
		keep = string(b)
	}
	res, err := c.env.DB.ExecContext(ctx, `UPDATE chat_msg SET body='', payload=?, image_id=NULL, deleted_at=?, deleted_by=? WHERE id=? AND deleted_at IS NULL`,
		keep, now, p.PersonID, m.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	if n, _ := res.RowsAffected(); n > 0 && m.ImageID != "" {
		if err := c.DeleteImageFiles([]string{m.ImageID}); err != nil && c.env.Log != nil {
			c.env.Log.Warn("chat delete image cleanup failed", "err", err)
		}
	}
	m, _ = c.Message(ctx, m.ID)
	if n, _ := res.RowsAffected(); n > 0 {
		c.FireMessage(m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"msg": c.View(p, m)})
}
