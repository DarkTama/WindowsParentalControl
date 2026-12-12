package family

import (
	"context"
	"database/sql"
	"sync/atomic"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

// Default quiet hours of a child; the admin changes them per child.
const (
	DefaultQuietFrom = "21:30"
	DefaultQuietTo   = "06:30"
)

// FamilyPolicy is the admin-reads-all policy. The admin is a participant of
// every chat that has them and an observer of any other chat. The admin may
// delete anything; a child deletes their own message within the window, the
// text staying visible to the admin until retention.
type FamilyPolicy struct {
	db     *store.DB
	window time.Duration
	// adminID is cached because OnConversationCreated runs inside the
	// transaction that creates the chat, where a database call would wait for
	// that same transaction forever (the database has one connection).
	adminID atomic.Int64
}

// NewFamilyPolicy builds the policy; window is how long a child may delete.
func NewFamilyPolicy(db *store.DB, window time.Duration) *FamilyPolicy {
	if window <= 0 {
		window = 15 * time.Minute
	}
	p := &FamilyPolicy{db: db, window: window}
	var id int64
	if db.QueryRow(`SELECT id FROM chat_person WHERE role=? AND ref IS NULL ORDER BY id LIMIT 1`, RoleAdmin).Scan(&id) == nil {
		p.adminID.Store(id)
	}
	return p
}

// SetAdmin tells the policy which person is the admin.
func (p *FamilyPolicy) SetAdmin(id int64) { p.adminID.Store(id) }

func (p *FamilyPolicy) CanRead(_ chat.Principal, _ chat.Conv, m *chat.Member) bool { return m != nil }

func (p *FamilyPolicy) CanPost(_ chat.Principal, _ chat.Conv, m *chat.Member) bool {
	return m != nil && m.Mode == chat.ModeParticipant && !m.Closed
}

func (p *FamilyPolicy) CanDelete(pr chat.Principal, msg chat.Message, m *chat.Member, nowUnix int64) bool {
	if m == nil || msg.DeletedAt != 0 {
		return false
	}
	if pr.Role == RoleAdmin {
		return true
	}
	return !m.Closed && msg.SenderID != 0 && msg.SenderID == pr.PersonID &&
		nowUnix-msg.CreatedAt <= int64(p.window.Seconds())
}

func (p *FamilyPolicy) OnConversationCreated(context.Context, chat.Conv) []int64 {
	if id := p.adminID.Load(); id > 0 {
		return []int64{id}
	}
	return nil
}

// QuietHours: the stored pair when both are set; a child without one gets the
// default; the admin has none unless set.
func (p *FamilyPolicy) QuietHours(personID int64) (string, string) {
	var from, to sql.NullString
	_ = p.db.QueryRow(`SELECT quiet_from, quiet_to FROM chat_person_pref WHERE person_id=?`, personID).Scan(&from, &to)
	if from.Valid && to.Valid && from.String != "" && to.String != "" {
		return from.String, to.String
	}
	var role string
	if p.db.QueryRow(`SELECT role FROM chat_person WHERE id=?`, personID).Scan(&role) == nil && role == RoleChild {
		return DefaultQuietFrom, DefaultQuietTo
	}
	return "", ""
}

// KeepOriginal: when a child deletes, the text is kept for the admin.
func (p *FamilyPolicy) KeepOriginal(pr chat.Principal, _ chat.Message) bool {
	return pr.Role != RoleAdmin
}

// ShowOriginal: only the admin sees a deleted message's text.
func (p *FamilyPolicy) ShowOriginal(pr chat.Principal, _ chat.Message) bool {
	return pr.Role == RoleAdmin
}
