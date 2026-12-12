package chat

import "context"

// Conv is a conversation row.
type Conv struct {
	ID        int64
	Kind      string // "group" | "direct"
	Title     string
	Key       string
	CreatedAt int64
}

// Member modes.
const (
	ModeParticipant = "participant"
	ModeObserver    = "observer"
)

// Member is one chat_member row.
type Member struct {
	ConvID     int64
	PersonID   int64
	Mode       string
	SinceMsgID int64
	LastReadID int64
	Closed     bool
}

// Policy decides what a caller may do. Core checks membership first and
// passes the caller's Member row (nil when not a member).
type Policy interface {
	CanRead(p Principal, c Conv, m *Member) bool
	CanPost(p Principal, c Conv, m *Member) bool
	CanDelete(p Principal, msg Message, m *Member, nowUnix int64) bool
	// OnConversationCreated returns persons to add as observers of a
	// conversation that was just created.
	OnConversationCreated(ctx context.Context, c Conv) []int64
	// QuietHours returns "HH:MM" bounds for a person; empty means none.
	QuietHours(personID int64) (from, to string)
}

// DefaultPolicy: members read and post, the sender deletes inside the delete
// window, nobody observes, no quiet hours.
type DefaultPolicy struct {
	DeleteWindowSeconds int64
}

func (DefaultPolicy) CanRead(_ Principal, _ Conv, m *Member) bool { return m != nil }

func (DefaultPolicy) CanPost(_ Principal, _ Conv, m *Member) bool {
	return m != nil && m.Mode == ModeParticipant && !m.Closed
}

func (d DefaultPolicy) CanDelete(p Principal, msg Message, m *Member, nowUnix int64) bool {
	if m == nil || m.Closed || msg.SenderID == 0 || msg.SenderID != p.PersonID || msg.DeletedAt != 0 {
		return false
	}
	w := d.DeleteWindowSeconds
	if w <= 0 {
		w = 15 * 60
	}
	return nowUnix-msg.CreatedAt <= w
}

func (DefaultPolicy) OnConversationCreated(context.Context, Conv) []int64 { return nil }

func (DefaultPolicy) QuietHours(int64) (string, string) { return "", "" }
