package family

// Wire shapes of the project 5 tunnel RPC ops. Both sides test against the
// golden files in testdata/rpc/. Fields are only ever added.
//
//	PC → VPS: fam.snapshot, fam.card.upsert, fam.session.create
//	VPS → PC: fam.unread
//	P4 op devices.list gains kind, status and personId per entry.

// DayPlan is one day of a child's schedule.
type DayPlan struct {
	Date        string `json:"date"`
	Minutes     int    `json:"minutes"`
	Start       string `json:"start"`
	End         string `json:"end"`
	IsException bool   `json:"isException"`
}

// SnapshotChild is one child in fam.snapshot.
type SnapshotChild struct {
	Sid          string    `json:"sid"`
	Name         string    `json:"name"`
	RemainingMin int       `json:"remainingMin"`
	UsedMin      int       `json:"usedMin"`
	TotalMin     int       `json:"totalMin"`
	Today        DayPlan   `json:"today"`
	Week         []DayPlan `json:"week"`
	Active       bool      `json:"active"`
	Locked       bool      `json:"locked"`
	LinkMode     string    `json:"linkMode"` // required | remind | off
	Capped       bool      `json:"capped"`
}

// SnapshotArgs is the argument of fam.snapshot.
type SnapshotArgs struct {
	Children []SnapshotChild `json:"children"`
	AsOf     int64           `json:"asOf"`
}

// CardUpsertArgs is the argument of fam.card.upsert.
type CardUpsertArgs struct {
	RefKind  string         `json:"refKind"` // grace | turn
	RefID    string         `json:"refId"`
	ChildSid string         `json:"childSid"`
	Kind     string         `json:"kind"`  // extra_time | schedule | day_off | turn
	State    string         `json:"state"` // queued | pending | approved | partial | declined | cancelled | expired | dropped
	Payload  map[string]any `json:"payload"`
	QueueSeq *int64         `json:"queueSeq"`
}

// SessionCreateArgs is the argument of fam.session.create.
type SessionCreateArgs struct {
	ChildSid  string `json:"childSid"`
	ChildName string `json:"childName"`
	To        string `json:"to"` // chat | ask
}

// SessionCreateReply is the reply of fam.session.create.
type SessionCreateReply struct {
	URL       string `json:"url"` // https://<domain>/pc#<token>
	ExpiresAt int64  `json:"expiresAt"`
}

// UnreadArgs is the argument of fam.unread (VPS → PC).
type UnreadArgs struct {
	ChildSid string `json:"childSid"`
	Count    int    `json:"count"`
}

// DeviceEntry is one entry of the devices.list reply.
type DeviceEntry struct {
	ID           string `json:"id"`
	ChildSid     string `json:"childSid"`
	ChildName    string `json:"childName"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`   // phone | pc
	Status       string `json:"status"` // active | pending | revoked
	PersonID     *int64 `json:"personId"`
	PendingSince *int64 `json:"pendingSince,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
	LastSeenAt   *int64 `json:"lastSeenAt"`
	Revoked      bool   `json:"revoked"`
}
