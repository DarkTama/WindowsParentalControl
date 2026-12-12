package chat

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

// Principal is who is calling. Role is "admin", "child" or "member" as stored
// on the person; the core treats it as an opaque string. Method says how the
// caller signed in (passkey, device, pc_session) and CredentialID names the
// credential, so revoking it can remove what hangs off it.
type Principal struct {
	PersonID     int64
	Role         string
	Method       string
	CredentialID string
	NeedsPin     bool
}

// Limits are the size and rate values of the plan. They are values, not
// literals in handlers; tests can shrink them.
type Limits struct {
	MessageChars      int
	MessagesPerMinute int
	DeleteWindow      time.Duration
	HistoryPage       int

	ImageMaxBytes      int64
	ThumbMaxBytes      int64
	ImageMaxSide       int
	ThumbMaxSide       int
	ImagesPerDay       int
	ImagesPerHour      int
	AdminImagesPerDay  int
	ConcurrentUploads  int
	MinFreeDiskPercent int
	OrphanImageAge     time.Duration

	WSPing       time.Duration
	WSDead       time.Duration
	WSFrameBytes int
	MaxSockets   int

	RetentionMonths int
	RetentionTime   string
}

// DefaultLimits returns the values fixed in the plan's Global Constraints.
func DefaultLimits() Limits {
	return Limits{
		MessageChars: 2000, MessagesPerMinute: 20, DeleteWindow: 15 * time.Minute, HistoryPage: 50,
		ImageMaxBytes: 1536 << 10, ThumbMaxBytes: 150 << 10, ImageMaxSide: 2048, ThumbMaxSide: 640,
		ImagesPerDay: 30, ImagesPerHour: 6, AdminImagesPerDay: 100, ConcurrentUploads: 4,
		MinFreeDiskPercent: 10, OrphanImageAge: time.Hour,
		WSPing: 25 * time.Second, WSDead: 60 * time.Second, WSFrameBytes: 64 << 10, MaxSockets: 50,
		RetentionMonths: 3, RetentionTime: "03:40",
	}
}

// PushMessage is what the core asks the pusher to deliver to one person.
type PushMessage struct {
	Title  string
	Body   string
	Tag    string
	URL    string
	ConvID int64
	MsgID  int64
	// Urgent bypasses quiet hours and coalescing.
	Urgent bool
}

// Pusher delivers a notification to every subscription of a person. It is
// implemented by internal/push (Task 6). Delivery problems never reach the
// caller: a message is always delivered in-app.
type Pusher interface {
	Notify(ctx context.Context, personID int64, m PushMessage)
}

// Env is everything the core needs from outside. cmd/pcserver fills it.
type Env struct {
	DB           *store.DB
	Log          *slog.Logger
	Now          func() time.Time
	Location     *time.Location
	Limits       Limits
	Authenticate func(*http.Request) (Principal, bool)
	// CheckOrigin is the CSRF check for unsafe methods; nil means the Origin
	// header must name this host (or Sec-Fetch-Site: same-origin).
	CheckOrigin func(*http.Request) bool
	Policy       Policy
	Pusher       Pusher

	OnMessage []func(Message)
	OnPurge   []func(msgIDs []int64)
	OnSweep   []func(ctx context.Context, now time.Time)
	OnRead    []func(personID, convID, upTo int64)
	// OnCredentialGone runs when a credential is revoked or logged out, after
	// the core removed what hung off it (its push subscriptions).
	OnCredentialGone []func(credentialID string)

	// Disabled says the deployment switched chat off (nil: always on). While it
	// is true, sockets are refused and the message, read, delete and image
	// routes answer 403 chat_disabled; /api/chat/me, push and admin settings
	// keep working, and adapters can still post through the core.
	Disabled func() bool
}
