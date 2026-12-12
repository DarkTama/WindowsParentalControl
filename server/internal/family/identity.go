package family

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/devices"
)

// Roles of chat persons in this deployment.
const (
	RoleAdmin = "admin"
	RoleChild = "child"
)

// Device kinds of the devices table.
const (
	KindPhone = "phone"
	KindPC    = "pc"
)

// adminName is the display name of the admin person until the owner chooses another.
const adminName = "Orang tua"

// identity answers chat.Env.Authenticate: an admin session is the admin
// person; a live device cookie (phone or PC session) is that device's child.
// A pending, revoked, idle or expired device is nobody.
type identity struct {
	d    app.Deps
	core *chat.Core
	// Seams, so the tests do not need the whole HTTP stack.
	adminSession func(r *http.Request) (ok bool, sessionID string)
	device       func(r *http.Request) (childSid, deviceID string, ok bool)
	needsPin     func(r *http.Request, personID int64, credentialID string) bool
}

func newIdentity(d app.Deps, core *chat.Core) *identity {
	return &identity{
		d: d, core: core,
		adminSession: func(r *http.Request) (bool, string) { return auth.Identify(d, r) },
		device: func(r *http.Request) (string, string, bool) {
			if devices.Default == nil {
				return "", "", false
			}
			return devices.Default.Identify(nil, r)
		},
		needsPin: func(r *http.Request, personID int64, credentialID string) bool {
			return checkPinRequired(d, r, personID, credentialID)
		},
	}
}

func (i *identity) authenticate(r *http.Request) (chat.Principal, bool) {
	ctx := r.Context()
	if ok, sess := i.adminSession(r); ok {
		id, err := i.adminPerson(ctx)
		if err != nil {
			return chat.Principal{}, false
		}
		return chat.Principal{PersonID: id, Role: RoleAdmin, Method: "passkey", CredentialID: sess}, true
	}
	sid, devID, ok := i.device(r)
	if !ok {
		return chat.Principal{}, false
	}
	var kind string
	var person sql.NullInt64
	var expires sql.NullInt64
	err := i.d.DB.QueryRowContext(ctx, `SELECT kind, person_id, expires_at FROM devices WHERE device_id=? AND status='active'`, devID).Scan(&kind, &person, &expires)
	if err != nil {
		return chat.Principal{}, false
	}
	if expires.Valid && i.d.Now().Unix() >= expires.Int64 {
		return chat.Principal{}, false
	}
	pid := person.Int64
	if !person.Valid {
		// A device linked before its child had a chat person: find the person by SID and remember it.
		if err := i.d.DB.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref=? AND disabled_at IS NULL`, RoleChild, sid).Scan(&pid); err != nil {
			return chat.Principal{}, false
		}
		_, _ = i.d.DB.ExecContext(ctx, `UPDATE devices SET person_id=? WHERE device_id=? AND person_id IS NULL`, pid, devID)
	}
	// The person must be a live child whose SID is the device's SID.
	var role, ref string
	var off sql.NullInt64
	if err := i.d.DB.QueryRowContext(ctx, `SELECT role, COALESCE(ref,''), disabled_at FROM chat_person WHERE id=?`, pid).Scan(&role, &ref, &off); err != nil {
		return chat.Principal{}, false
	}
	if role != RoleChild || ref != sid || off.Valid {
		return chat.Principal{}, false
	}
	method := "device"
	if kind == KindPC {
		method = "pc_session"
	}
	needsPin := i.needsPin != nil && i.needsPin(r, pid, devID)
	return chat.Principal{PersonID: pid, Role: RoleChild, Method: method, CredentialID: devID, NeedsPin: needsPin}, true
}

// adminPerson returns the admin's chat person, creating it when the first
// passkey was enrolled before the person existed.
func (i *identity) adminPerson(ctx context.Context) (int64, error) {
	var id int64
	err := i.d.DB.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref IS NULL ORDER BY id LIMIT 1`, RoleAdmin).Scan(&id)
	if err == nil {
		return id, nil
	}
	p, err := i.core.EnsurePerson(ctx, RoleAdmin, "", adminName)
	if err != nil {
		return 0, err
	}
	return p.ID, nil
}
