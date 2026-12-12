package chat

import (
	"context"
	"net/http"
)

type readReq struct {
	Conv int64 `json:"conv"`
	UpTo int64 `json:"upTo"`
}

// handleRead moves the caller's read mark forward. An observer's mark never
// moves (no receipts), and the mark never goes back or past the newest
// message of the conversation.
func (c *Core) handleRead(w http.ResponseWriter, r *http.Request) {
	p, ok := c.who(w, r)
	if !ok {
		return
	}
	if c.off(w) {
		return
	}
	var req readReq
	if !decode(w, r, &req) {
		return
	}
	last, status, code := c.markRead(r.Context(), p, req.Conv, req.UpTo)
	if code != "" {
		fail(w, status, code)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lastReadId": last})
}

func (c *Core) markRead(ctx context.Context, p Principal, convID, upTo int64) (int64, int, string) {
	if !c.CanRead(ctx, p, convID) {
		return 0, http.StatusNotFound, "not_found"
	}
	mem, err := c.Member(ctx, convID, p.PersonID)
	if err != nil || mem == nil {
		return 0, http.StatusNotFound, "not_found"
	}
	if mem.Mode == ModeObserver || mem.Closed || upTo <= 0 {
		return mem.LastReadID, http.StatusOK, ""
	}
	var newest int64
	if err := c.env.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM chat_msg WHERE conv_id=?`, convID).Scan(&newest); err != nil {
		return 0, http.StatusInternalServerError, "server"
	}
	clamped := min(upTo, newest)
	res, err := c.env.DB.ExecContext(ctx, `UPDATE chat_member SET last_read_id=? WHERE conv_id=? AND person_id=? AND last_read_id<?`,
		clamped, convID, p.PersonID, clamped)
	if err != nil {
		return 0, http.StatusInternalServerError, "server"
	}
	last := mem.LastReadID
	if n, _ := res.RowsAffected(); n > 0 {
		last = clamped
		c.FireRead(p.PersonID, convID, clamped)
	}
	return last, http.StatusOK, ""
}
