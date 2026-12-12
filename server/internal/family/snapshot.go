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

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
)

// Hub is the subset of the WebSocket hub that the family adapter uses to push
// card updates and PC snapshots to connected clients.
type Hub interface {
	Broadcast(convID int64, frame any)
	ToPerson(personID int64, frame any)
}

// SnapshotFrame is the WebSocket frame pushed to connected clients on snapshot
// updates or PC online/offline transitions.
type SnapshotFrame struct {
	Type     string          `json:"t"`
	Children []SnapshotChild `json:"children"`
	AsOf     int64           `json:"asOf"`
	PCOnline bool            `json:"pcOnline"`
}

type dayOffTemplate struct {
	Minutes int    `json:"minutes"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

func defaultDayOffTemplate() dayOffTemplate {
	return dayOffTemplate{Minutes: 480, Start: "07:00", End: "22:00"}
}

type familyService struct {
	d       app.Deps
	core    *chat.Core
	persons *persons

	hubMu sync.RWMutex
	hub   Hub

	cardsMu    sync.Mutex
	linkDecide func(ctx context.Context, cardID int64, refID, action string) (CardView, int, string, error)
	// linkHTTP answers decide requests for link cards (Task 12, links.go).
	linkHTTP func(w http.ResponseWriter, r *http.Request, cardID int64, action, reason string)

	askMu    sync.Mutex
	askLocks *askInFlight
}

func newFamilyService(d app.Deps, core *chat.Core, p *persons) *familyService {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &familyService{
		d:        d,
		core:     core,
		persons:  p,
		askLocks: &askInFlight{},
	}
}

func (f *familyService) setHub(h Hub) {
	f.hubMu.Lock()
	f.hub = h
	f.hubMu.Unlock()
}

func (f *familyService) getHub() Hub {
	f.hubMu.RLock()
	h := f.hub
	f.hubMu.RUnlock()
	return h
}

func (f *familyService) now() time.Time {
	if f.d.Now != nil {
		return f.d.Now()
	}
	return time.Now()
}

func (f *familyService) location() *time.Location {
	if f.d.Cfg.Location != nil {
		return f.d.Cfg.Location
	}
	return time.Local
}

func (f *familyService) pcOnline() bool {
	return f.d.Tunnel != nil && f.d.Tunnel.Online()
}

func (f *familyService) dayOffTemplate(ctx context.Context) dayOffTemplate {
	tmpl := defaultDayOffTemplate()
	var raw string
	if err := f.d.DB.QueryRowContext(ctx, `SELECT v FROM server_kv WHERE k='dayoff_template'`).Scan(&raw); err == nil && raw != "" {
		var parsed dayOffTemplate
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			if parsed.Minutes > 0 && parsed.Minutes <= 480 {
				tmpl.Minutes = parsed.Minutes
			}
			if parsed.Start != "" {
				tmpl.Start = parsed.Start
			}
			if parsed.End != "" {
				tmpl.End = parsed.End
			}
		}
	}
	return tmpl
}

func (f *familyService) handleSnapshotOp(ctx context.Context, pcID string, raw json.RawMessage) (any, error) {
	var args SnapshotArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, errors.New("bad_snapshot")
	}
	if args.Children == nil {
		args.Children = []SnapshotChild{}
	}
	if args.AsOf <= 0 {
		args.AsOf = f.now().Unix()
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	if pcID == "" {
		pcID = "default"
	}
	if _, err := f.d.DB.ExecContext(ctx, `INSERT OR REPLACE INTO fam_snapshot(pc_id, json, as_of) VALUES(?,?,?)`,
		pcID, string(encoded), args.AsOf); err != nil {
		return nil, err
	}
	f.broadcastSnapshot(ctx, args, true)
	return map[string]bool{"ok": true}, nil
}

// BroadcastSnapshot pushes the latest stored snapshot (for example when the PC
// disconnects so clients immediately see pcOnline=false).
func (f *familyService) BroadcastSnapshot(ctx context.Context, pcOnline bool) {
	snap, _, err := f.latestSnapshot(ctx)
	if err != nil {
		return
	}
	f.broadcastSnapshot(ctx, snap, pcOnline)
}

func (f *familyService) broadcastSnapshot(ctx context.Context, snap SnapshotArgs, online bool) {
	h := f.getHub()
	if h == nil {
		return
	}
	if adminID := f.adminPersonID(ctx); adminID > 0 {
		h.ToPerson(adminID, SnapshotFrame{
			Type:     "snapshot",
			Children: snap.Children,
			AsOf:     snap.AsOf,
			PCOnline: online,
		})
	}
	for _, c := range snap.Children {
		var pid int64
		if err := f.d.DB.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref=? AND disabled_at IS NULL`,
			RoleChild, c.Sid).Scan(&pid); err == nil && pid > 0 {
			h.ToPerson(pid, SnapshotFrame{
				Type:     "snapshot",
				Children: []SnapshotChild{c},
				AsOf:     snap.AsOf,
				PCOnline: online,
			})
		}
	}
}

func (f *familyService) latestSnapshot(ctx context.Context) (SnapshotArgs, bool, error) {
	var raw string
	var asOf int64
	err := f.d.DB.QueryRowContext(ctx, `SELECT json, as_of FROM fam_snapshot ORDER BY as_of DESC LIMIT 1`).Scan(&raw, &asOf)
	if errors.Is(err, sql.ErrNoRows) {
		return SnapshotArgs{Children: []SnapshotChild{}}, false, nil
	}
	if err != nil {
		return SnapshotArgs{}, false, err
	}
	var snap SnapshotArgs
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return SnapshotArgs{}, false, err
	}
	if snap.AsOf == 0 {
		snap.AsOf = asOf
	}
	if snap.Children == nil {
		snap.Children = []SnapshotChild{}
	}
	return snap, true, nil
}

func (f *familyService) handleGetSnapshot(w http.ResponseWriter, r *http.Request) {
	p, ok := f.core.Who(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	snap, found, err := f.latestSnapshot(ctx)
	if err != nil {
		writeFamErr(w, http.StatusInternalServerError, "server")
		return
	}
	children := []SnapshotChild{}
	switch p.Role {
	case RoleAdmin:
		if found {
			children = snap.Children
		}
	case RoleChild:
		var sid string
		if err := f.d.DB.QueryRowContext(ctx, `SELECT COALESCE(ref,'') FROM chat_person WHERE id=?`, p.PersonID).Scan(&sid); err == nil && sid != "" {
			for _, c := range snap.Children {
				if c.Sid == sid {
					children = append(children, c)
				}
			}
		}
	}
	asOf := int64(0)
	asOfLabel := ""
	if found && snap.AsOf > 0 {
		asOf = snap.AsOf
		asOfLabel = "per " + time.Unix(asOf, 0).In(f.location()).Format("15:04")
	}
	writeFamJSON(w, http.StatusOK, map[string]any{
		"children":  children,
		"asOf":      asOf,
		"asOfLabel": asOfLabel,
		"pcOnline":  f.pcOnline(),
	})
}

func (f *familyService) adminPersonID(ctx context.Context) int64 {
	var id int64
	if err := f.d.DB.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref IS NULL ORDER BY id LIMIT 1`, RoleAdmin).Scan(&id); err == nil {
		return id
	}
	if f.persons != nil {
		return f.persons.ensureAdmin(ctx)
	}
	return 0
}

func (f *familyService) childPersonBySid(ctx context.Context, sid string) (int64, string, error) {
	var id int64
	var name string
	err := f.d.DB.QueryRowContext(ctx, `SELECT id, display_name FROM chat_person WHERE role=? AND ref=?`, RoleChild, sid).Scan(&id, &name)
	if err == nil {
		return id, name, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", err
	}
	// If the child exists in the mirrored children table before hello synced,
	// ensure their chat person and conversations now.
	var cname string
	if err := f.d.DB.QueryRowContext(ctx, `SELECT name FROM children WHERE sid=? LIMIT 1`, sid).Scan(&cname); err != nil {
		return 0, "", err
	}
	person, err := f.core.EnsurePerson(ctx, RoleChild, sid, cname)
	if err != nil {
		return 0, "", err
	}
	if adm := f.adminPersonID(ctx); adm > 0 {
		_, _ = f.core.EnsureDirect(ctx, adm, person.ID)
	}
	return person.ID, person.DisplayName, nil
}

func (f *familyService) childSidByPerson(ctx context.Context, personID int64) (string, string, error) {
	var sid, name string
	err := f.d.DB.QueryRowContext(ctx, `SELECT COALESCE(ref,''), display_name FROM chat_person WHERE id=? AND role=?`, personID, RoleChild).Scan(&sid, &name)
	if err != nil || sid == "" {
		return "", "", errors.New("unknown_child")
	}
	return sid, name, nil
}

func (f *familyService) childDirectConv(ctx context.Context, childPersonID int64) (int64, error) {
	adminID := f.adminPersonID(ctx)
	if adminID <= 0 {
		return 0, errors.New("no_admin")
	}
	return f.core.EnsureDirect(ctx, adminID, childPersonID)
}

func writeFamJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeFamErr(w http.ResponseWriter, status int, code string) {
	writeFamJSON(w, status, map[string]string{"code": code})
}

func decodeSmallJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeFamErr(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func cleanLine(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	rs := []rune(s)
	if len(rs) > maxRunes {
		return string(rs[:maxRunes])
	}
	return s
}
