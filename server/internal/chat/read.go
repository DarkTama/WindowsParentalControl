package chat

import (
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
	var req readReq
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	if !c.CanRead(ctx, p, req.Conv) {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	mem, err := c.Member(ctx, req.Conv, p.PersonID)
	if err != nil || mem == nil {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	if mem.Mode == ModeObserver || mem.Closed || req.UpTo <= 0 {
		writeJSON(w, http.StatusOK, map[string]any{"lastReadId": mem.LastReadID})
		return
	}
	var newest int64
	if err := c.env.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM chat_msg WHERE conv_id=?`, req.Conv).Scan(&newest); err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	upTo := min(req.UpTo, newest)
	res, err := c.env.DB.ExecContext(ctx, `UPDATE chat_member SET last_read_id=? WHERE conv_id=? AND person_id=? AND last_read_id<?`,
		upTo, req.Conv, p.PersonID, upTo)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	last := mem.LastReadID
	if n, _ := res.RowsAffected(); n > 0 {
		last = upTo
		c.FireRead(p.PersonID, req.Conv, upTo)
	}
	writeJSON(w, http.StatusOK, map[string]any{"lastReadId": last})
}
