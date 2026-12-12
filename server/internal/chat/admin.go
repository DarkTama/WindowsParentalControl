package chat

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

func init() {
	addRoutes(func(mux *http.ServeMux, c *Core) {
		mux.HandleFunc("GET /api/chat/admin/settings", c.handleAdminSettingsGet)
		mux.HandleFunc("POST /api/chat/admin/settings", c.handleAdminSettingsPost)
		mux.HandleFunc("GET /api/chat/admin/retention/preview", c.handleAdminRetentionPreview)
		mux.HandleFunc("GET /api/chat/admin/storage", c.handleAdminStorage)
		mux.HandleFunc("POST /api/chat/admin/retention/run", c.handleAdminRetentionRun)
	})
}

// AdminAware is an optional extension of Policy. When a Policy does not
// implement it, Principal.Role == "admin" decides.
type AdminAware interface {
	IsAdmin(p Principal) bool
}

func (c *Core) isAdmin(p Principal) bool {
	if aa, ok := c.env.Policy.(AdminAware); ok {
		return aa.IsAdmin(p)
	}
	return p.Role == "admin"
}

func (c *Core) requireAdmin(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := c.who(w, r)
	if !ok {
		return Principal{}, false
	}
	if !c.isAdmin(p) {
		fail(w, http.StatusForbidden, "forbidden")
		return Principal{}, false
	}
	return p, true
}

// QuietPrefEntry is one non-admin person's quiet hours in admin settings.
type QuietPrefEntry struct {
	PersonID int64  `json:"personId"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type adminSettingsResp struct {
	RetentionMonths int              `json:"retentionMonths"`
	AdminName       string           `json:"adminName"`
	QuietDefaults   []QuietPrefEntry `json:"quietDefaults"`
}

func (c *Core) loadAdminSettings(ctx context.Context, adminPersonID int64) (adminSettingsResp, error) {
	resp := adminSettingsResp{
		RetentionMonths: c.RetentionMonths(ctx),
		QuietDefaults:   []QuietPrefEntry{},
	}
	if err := c.env.DB.QueryRowContext(ctx, `SELECT display_name FROM chat_person WHERE id=?`, adminPersonID).Scan(&resp.AdminName); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return resp, err
	}
	rows, err := c.env.DB.QueryContext(ctx, `SELECT p.id, p.display_name, p.role, COALESCE(pref.quiet_from,''), COALESCE(pref.quiet_to,'')
		FROM chat_person p
		LEFT JOIN chat_person_pref pref ON pref.person_id = p.id
		WHERE p.role <> 'admin' AND p.disabled_at IS NULL
		ORDER BY p.id`)
	if err != nil {
		return resp, err
	}
	defer rows.Close()
	for rows.Next() {
		var e QuietPrefEntry
		if err := rows.Scan(&e.PersonID, &e.Name, &e.Role, &e.From, &e.To); err != nil {
			return resp, err
		}
		resp.QuietDefaults = append(resp.QuietDefaults, e)
	}
	if err := rows.Err(); err != nil {
		return resp, err
	}
	rows.Close()
	// The policy may query the database. The store has one connection, so it must
	// not run while rows still holds it: that deadlocked the whole server.
	for i := range resp.QuietDefaults {
		if e := &resp.QuietDefaults[i]; e.From == "" || e.To == "" {
			e.From, e.To = c.env.Policy.QuietHours(e.PersonID)
		}
	}
	return resp, nil
}

func (c *Core) handleAdminSettingsGet(w http.ResponseWriter, r *http.Request) {
	p, ok := c.requireAdmin(w, r)
	if !ok {
		return
	}
	resp, err := c.loadAdminSettings(r.Context(), p.PersonID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (c *Core) handleAdminSettingsPost(w http.ResponseWriter, r *http.Request) {
	p, ok := c.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		RetentionMonths *int             `json:"retentionMonths"`
		AdminName       *string          `json:"adminName"`
		QuietDefaults   []QuietPrefEntry `json:"quietDefaults"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.RetentionMonths != nil && !AllowedRetentionMonths(*req.RetentionMonths) {
		fail(w, http.StatusBadRequest, "bad_retention_months")
		return
	}
	var cleanName string
	if req.AdminName != nil {
		cleanName = strings.TrimSpace(*req.AdminName)
		if cleanName == "" || utf8.RuneCountInString(cleanName) > 64 {
			fail(w, http.StatusBadRequest, "bad_admin_name")
			return
		}
	}
	for _, q := range req.QuietDefaults {
		if q.PersonID <= 0 {
			fail(w, http.StatusBadRequest, "bad_person")
			return
		}
		var one int
		if err := c.env.DB.QueryRowContext(ctx, `SELECT 1 FROM chat_person WHERE id=?`, q.PersonID).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				fail(w, http.StatusBadRequest, "bad_person")
			} else {
				fail(w, http.StatusInternalServerError, "server")
			}
			return
		}
		if q.From == "" && q.To == "" {
			continue
		}
		if _, ok1 := parseHM(q.From); !ok1 {
			fail(w, http.StatusBadRequest, "bad_quiet_hours")
			return
		}
		if _, ok2 := parseHM(q.To); !ok2 {
			fail(w, http.StatusBadRequest, "bad_quiet_hours")
			return
		}
	}

	tx, err := c.env.DB.BeginTx(ctx, nil)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	defer tx.Rollback()

	if req.RetentionMonths != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO server_kv(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
			retentionKVKey, strconv.Itoa(*req.RetentionMonths)); err != nil {
			fail(w, http.StatusInternalServerError, "server")
			return
		}
	}
	if req.AdminName != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_person SET display_name=? WHERE id=?`, cleanName, p.PersonID); err != nil {
			fail(w, http.StatusInternalServerError, "server")
			return
		}
	}
	for _, q := range req.QuietDefaults {
		var fromVal, toVal any
		if q.From != "" && q.To != "" {
			fromVal, toVal = q.From, q.To
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_person_pref(person_id, quiet_from, quiet_to) VALUES(?,?,?)
			ON CONFLICT(person_id) DO UPDATE SET quiet_from=excluded.quiet_from, quiet_to=excluded.quiet_to`,
			q.PersonID, fromVal, toVal); err != nil {
			fail(w, http.StatusInternalServerError, "server")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	resp, err := c.loadAdminSettings(ctx, p.PersonID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (c *Core) handleAdminRetentionPreview(w http.ResponseWriter, r *http.Request) {
	_, ok := c.requireAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	months := c.RetentionMonths(ctx)
	if raw := strings.TrimSpace(r.URL.Query().Get("months")); raw != "" {
		m, err := strconv.Atoi(raw)
		if err != nil || !AllowedRetentionMonths(m) {
			fail(w, http.StatusBadRequest, "bad_retention_months")
			return
		}
		months = m
	}
	prev, err := c.PreviewRetention(ctx, c.env.Now(), months)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	writeJSON(w, http.StatusOK, prev)
}

type storageResp struct {
	DiskTotal      uint64  `json:"diskTotal"`
	DiskFree       uint64  `json:"diskFree"`
	FreePercent    float64 `json:"freePercent"`
	Level          string  `json:"level"`
	Amber          bool    `json:"amber"`
	Red            bool    `json:"red"`
	ChatImageBytes int64   `json:"chatImageBytes"`
	DBBytes        int64   `json:"dbBytes"`
	ImageCount     int64   `json:"imageCount"`
	MessageCount   int64   `json:"messageCount"`
	Oldest         int64   `json:"oldest"`
	NextRunAt      int64   `json:"nextRunAt"`
}

func (c *Core) handleAdminStorage(w http.ResponseWriter, r *http.Request) {
	_, ok := c.requireAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	st, err := c.StorageStats(ctx)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	resp := storageResp{
		DiskTotal:      st.DiskTotal,
		DiskFree:       st.DiskFree,
		Level:          "unknown",
		ChatImageBytes: st.ChatImageBytes,
		DBBytes:        st.DBBytes,
		ImageCount:     st.ImageCount,
		MessageCount:   st.MessageCount,
		NextRunAt:      c.NextRetentionRun(c.env.Now()).Unix(),
	}
	if !st.Oldest.IsZero() {
		resp.Oldest = st.Oldest.Unix()
	}
	if st.DiskTotal > 0 {
		resp.FreePercent = float64(st.DiskFree) * 100 / float64(st.DiskTotal)
		resp.Red = st.DiskFree*100 < st.DiskTotal*10
		resp.Amber = !resp.Red && st.DiskFree*100 < st.DiskTotal*20
		switch {
		case resp.Red:
			resp.Level = "red"
		case resp.Amber:
			resp.Level = "amber"
		default:
			resp.Level = "ok"
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (c *Core) handleAdminRetentionRun(w http.ResponseWriter, r *http.Request) {
	_, ok := c.requireAdmin(w, r)
	if !ok {
		return
	}
	res, err := c.RunRetention(r.Context(), c.env.Now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "server")
		return
	}
	writeJSON(w, http.StatusOK, res)
}
