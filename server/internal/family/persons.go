package family

import (
	"context"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

// persons keeps chat persons and conversations in step with what the PC says
// about its children (tunnel hello) and with the admin's enrolment.
type persons struct {
	db     *store.DB
	core   *chat.Core
	policy *FamilyPolicy
	now    func() time.Time
}

func (p *persons) log(msg string, err error) {
	if err != nil {
		p.core.Env().Log.Warn(msg, "err", err)
	}
}

// ensureAdmin makes the admin person (when an admin exists) and tells the policy.
func (p *persons) ensureAdmin(ctx context.Context) int64 {
	var has int
	p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_user`).Scan(&has)
	var id int64
	err := p.db.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref IS NULL ORDER BY id LIMIT 1`, RoleAdmin).Scan(&id)
	if err != nil {
		if has == 0 {
			return 0
		}
		a, err := p.core.EnsurePerson(ctx, RoleAdmin, "", AdminName(p.db))
		if err != nil {
			p.log("chat: create admin person", err)
			return 0
		}
		id = a.ID
	}
	p.policy.SetAdmin(id)
	_, _ = p.db.ExecContext(ctx, `UPDATE passkeys SET person_id=? WHERE person_id IS NULL`, id)
	return id
}

// onAdminEnrolled runs after a passkey was added.
func (p *persons) onAdminEnrolled(ctx context.Context) {
	if p.ensureAdmin(ctx) > 0 {
		p.syncAll(ctx)
	}
}

// onHello runs after the PC said which children it has. The tunnel already
// stored them in the children table.
func (p *persons) onHello(ctx context.Context, _ string, _ func(any) error) { p.syncAll(ctx) }

type childRow struct{ sid, name string }

// syncAll makes a person, a direct chat with the admin and a place in the
// family group for every child in the table; a child that is in no PC's list
// any more is disabled and their chats become read-only.
func (p *persons) syncAll(ctx context.Context) {
	adminID := p.ensureAdmin(ctx)
	rows, err := p.db.QueryContext(ctx, `SELECT sid, MIN(name) FROM children GROUP BY sid`)
	if err != nil {
		p.log("chat: read children", err)
		return
	}
	var kids []childRow
	for rows.Next() {
		var c childRow
		if rows.Scan(&c.sid, &c.name) == nil {
			kids = append(kids, c)
		}
	}
	rows.Close()

	now := p.now().Unix()
	live := map[string]bool{}
	var members []int64
	if adminID > 0 {
		members = append(members, adminID)
	}
	for _, k := range kids {
		live[k.sid] = true
		person, err := p.core.EnsurePerson(ctx, RoleChild, k.sid, k.name)
		if err != nil {
			p.log("chat: ensure child person", err)
			continue
		}
		members = append(members, person.ID)
		// A child who came back opens their chats again.
		_, _ = p.db.ExecContext(ctx, `UPDATE chat_member SET closed_at=NULL WHERE person_id=? AND closed_at IS NOT NULL`, person.ID)
		if adminID > 0 {
			if _, err := p.core.EnsureDirect(ctx, adminID, person.ID); err != nil {
				p.log("chat: ensure direct chat", err)
			}
		}
	}
	if len(members) > 0 {
		if _, err := p.core.EnsureGroup(ctx, "family", "", members); err != nil {
			p.log("chat: ensure family group", err)
		}
	}
	p.closeGone(ctx, live, now)
	p.observeAll(ctx, adminID)
}

// closeGone disables children no PC lists and closes their memberships.
func (p *persons) closeGone(ctx context.Context, live map[string]bool, now int64) {
	rows, err := p.db.QueryContext(ctx, `SELECT id, ref FROM chat_person WHERE role=? AND disabled_at IS NULL`, RoleChild)
	if err != nil {
		return
	}
	var gone []int64
	for rows.Next() {
		var id int64
		var ref string
		if rows.Scan(&id, &ref) == nil && !live[ref] {
			gone = append(gone, id)
		}
	}
	rows.Close()
	for _, id := range gone {
		_, _ = p.db.ExecContext(ctx, `UPDATE chat_person SET disabled_at=? WHERE id=?`, now, id)
		_, _ = p.db.ExecContext(ctx, `UPDATE chat_member SET closed_at=? WHERE person_id=? AND closed_at IS NULL`, now, id)
	}
}

// observeAll makes the admin a reader of every conversation they are not in
// (the policy does this at creation; this covers chats made before the admin existed).
func (p *persons) observeAll(ctx context.Context, adminID int64) {
	if adminID <= 0 {
		return
	}
	_, _ = p.db.ExecContext(ctx, `INSERT OR IGNORE INTO chat_member(conv_id, person_id, mode) SELECT id, ?, ? FROM chat_conv`, adminID, chat.ModeObserver)
}

// chainHello adds onHello after whatever hook the tunnel package already has.
func chainHello(f func(context.Context, string, func(any) error)) {
	prev := tunnel.OnHello
	tunnel.OnHello = func(ctx context.Context, pcID string, send func(v any) error) {
		if prev != nil {
			prev(ctx, pcID, send)
		}
		f(ctx, pcID, func(v any) error { return send(v) })
	}
}
