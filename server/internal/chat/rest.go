package chat

import (
	"context"
	"net/http"
)

func init() {
	addRoutes(func(mux *http.ServeMux, c *Core) {
		mux.HandleFunc("GET /api/chat/me", c.handleMe)
		mux.HandleFunc("GET /api/chat/msgs", c.handleList)
		mux.HandleFunc("POST /api/chat/msgs", c.handleSend)
		mux.HandleFunc("POST /api/chat/read", c.handleRead)
		mux.HandleFunc("POST /api/chat/delete", c.handleDelete)
	})
}

type memberView struct {
	PersonID int64  `json:"personId"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Mode     string `json:"mode"`
	// LastRead is the newest message id this member has read; the UI draws the
	// "Dibaca" ticks from it, also after a reload.
	LastRead int64 `json:"lastRead"`
}

type convView struct {
	ID        int64        `json:"id"`
	Kind      string       `json:"kind"`
	Title     string       `json:"title"`
	Unread    int          `json:"unread"`
	LastMsgID int64        `json:"lastMsgId"`
	Members   []memberView `json:"members"`
}

// handleMe answers who the caller is and which conversations they can read,
// with unread counts. Everything is selected by the caller's person id from
// the Principal.
func (c *Core) handleMe(w http.ResponseWriter, r *http.Request) {
	p, ok := c.who(w, r)
	if !ok {
		return
	}
	name, convs, status, code := c.loadMe(r.Context(), p)
	if code != "" {
		fail(w, status, code)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"personId": p.PersonID, "role": p.Role, "name": name, "method": p.Method, "convs": convs,
		"chatEnabled": !c.disabled(), "meta": c.Hub().ReadyMeta(p),
	})
}

func (c *Core) disabled() bool { return c.env.Disabled != nil && c.env.Disabled() }

// off answers 403 chat_disabled when chat is switched off.
func (c *Core) off(w http.ResponseWriter) bool {
	if c.disabled() {
		fail(w, http.StatusForbidden, "chat_disabled")
		return true
	}
	return false
}

func (c *Core) loadMe(ctx context.Context, p Principal) (string, []convView, int, string) {
	var name string
	if err := c.env.DB.QueryRowContext(ctx, `SELECT display_name FROM chat_person WHERE id=?`, p.PersonID).Scan(&name); err != nil {
		return "", nil, http.StatusUnauthorized, "unauthorized"
	}
	rows, err := c.env.DB.QueryContext(ctx, `SELECT v.id, v.kind, v.title, m.mode, m.since_msg_id, m.last_read_id FROM chat_member m
		JOIN chat_conv v ON v.id=m.conv_id WHERE m.person_id=? ORDER BY v.id`, p.PersonID)
	if err != nil {
		return "", nil, http.StatusInternalServerError, "server"
	}
	type row struct {
		cv          convView
		mode        string
		since, read int64
	}
	var list []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.cv.ID, &x.cv.Kind, &x.cv.Title, &x.mode, &x.since, &x.read); err != nil {
			rows.Close()
			return "", nil, http.StatusInternalServerError, "server"
		}
		list = append(list, x)
	}
	rows.Close()
	convs := make([]convView, 0, len(list))
	for _, x := range list {
		cv := x.cv
		cv.Members = []memberView{}
		_ = c.env.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM chat_msg WHERE conv_id=? AND id>?`, cv.ID, x.since).Scan(&cv.LastMsgID)
		if x.mode == ModeParticipant {
			_ = c.env.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_msg WHERE conv_id=? AND id>? AND id>? AND deleted_at IS NULL AND COALESCE(sender_id,0)<>?`,
				cv.ID, x.since, x.read, p.PersonID).Scan(&cv.Unread)
		}
		mr, err := c.env.DB.QueryContext(ctx, `SELECT p.id, p.display_name, p.role, m.mode, m.last_read_id FROM chat_member m JOIN chat_person p ON p.id=m.person_id
			WHERE m.conv_id=? ORDER BY p.id`, cv.ID)
		if err == nil {
			for mr.Next() {
				var mv memberView
				if mr.Scan(&mv.PersonID, &mv.Name, &mv.Role, &mv.Mode, &mv.LastRead) == nil {
					cv.Members = append(cv.Members, mv)
				}
			}
			mr.Close()
		}
		convs = append(convs, cv)
	}
	return name, convs, http.StatusOK, ""
}
