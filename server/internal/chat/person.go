package chat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
)

// Core is the chat service. Register builds it; routes and workers hang off it.
type Core struct {
	env      *Env
	notifier *Notifier
}

// Env returns the environment the core runs with (defaults filled in).
func (c *Core) Env() *Env { return c.env }

var (
	regMu      sync.Mutex
	registrars []func(mux *http.ServeMux, c *Core)
)

// addRoutes lets each file of the core mount its own routes from init(), so
// parallel tasks never edit the same line of Register.
func addRoutes(f func(mux *http.ServeMux, c *Core)) {
	regMu.Lock()
	registrars = append(registrars, f)
	regMu.Unlock()
}

// Register fills the defaults of env, builds the Core and mounts every
// route the core files added with addRoutes.
func Register(mux *http.ServeMux, env *Env) *Core {
	if env.Log == nil {
		env.Log = slog.Default()
	}
	if env.Now == nil {
		env.Now = timeNow
	}
	if env.Limits == (Limits{}) {
		env.Limits = DefaultLimits()
	}
	if env.Policy == nil {
		env.Policy = DefaultPolicy{DeleteWindowSeconds: int64(env.Limits.DeleteWindow.Seconds())}
	}
	if env.Authenticate == nil {
		env.Authenticate = func(*http.Request) (Principal, bool) { return Principal{}, false }
	}
	c := &Core{env: env}
	regMu.Lock()
	rs := append([]func(*http.ServeMux, *Core){}, registrars...)
	regMu.Unlock()
	for _, r := range rs {
		r(mux, c)
	}
	return c
}

// Person is a chat_person row.
type Person struct {
	ID          int64
	Role        string
	DisplayName string
	Ref         string
}

// EnsurePerson returns the person for (role, ref), creating it when missing.
// An existing person gets the new display name and is re-enabled. An empty
// ref means "the one person of this role without a ref" (the admin).
func (c *Core) EnsurePerson(ctx context.Context, role, ref, name string) (Person, error) {
	role, name = strings.TrimSpace(role), strings.TrimSpace(name)
	if role == "" || name == "" {
		return Person{}, errors.New("chat: role and name are required")
	}
	tx, err := c.env.DB.BeginTx(ctx, nil)
	if err != nil {
		return Person{}, err
	}
	defer tx.Rollback()
	var id int64
	if ref == "" {
		err = tx.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref IS NULL ORDER BY id LIMIT 1`, role).Scan(&id)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT id FROM chat_person WHERE role=? AND ref=?`, role, ref).Scan(&id)
	}
	switch {
	case err == nil:
		if _, err = tx.ExecContext(ctx, `UPDATE chat_person SET display_name=?, disabled_at=NULL WHERE id=?`, name, id); err != nil {
			return Person{}, err
		}
	case errors.Is(err, sql.ErrNoRows):
		var refv any
		if ref != "" {
			refv = ref
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_person(role, display_name, ref, created_at) VALUES(?,?,?,?)`,
			role, name, refv, c.env.Now().Unix())
		if err != nil {
			return Person{}, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return Person{}, err
		}
	default:
		return Person{}, err
	}
	if err := tx.Commit(); err != nil {
		return Person{}, err
	}
	return Person{ID: id, Role: role, DisplayName: name, Ref: ref}, nil
}

// RenamePerson changes a person's display name and tells every open chat, so
// the new name shows without a reload.
func (c *Core) RenamePerson(ctx context.Context, id int64, name string) error {
	name = strings.TrimSpace(name)
	if id <= 0 || name == "" {
		return errors.New("chat: id and name are required")
	}
	res, err := c.env.DB.ExecContext(ctx, `UPDATE chat_person SET display_name=? WHERE id=? AND display_name<>?`, name, id, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		c.Hub().BroadcastAll(map[string]any{"t": framePerson, "personId": id, "name": name})
	}
	return nil
}

// EnsureDirect returns the direct conversation between a and b, creating it
// (with both as participants) when missing. EnsureDirect(a,b) == EnsureDirect(b,a).
func (c *Core) EnsureDirect(ctx context.Context, a, b int64) (int64, error) {
	if a == b || a <= 0 || b <= 0 {
		return 0, errors.New("chat: a direct chat needs two different persons")
	}
	lo, hi := min(a, b), max(a, b)
	return c.ensureConv(ctx, "direct", fmt.Sprintf("direct:%d:%d", lo, hi), "", []int64{lo, hi})
}

// EnsureGroup returns the group with key, creating it and adding every member
// that is not in it yet. Existing members are left as they are.
func (c *Core) EnsureGroup(ctx context.Context, key, title string, members []int64) (int64, error) {
	if key == "" || strings.HasPrefix(key, "direct:") {
		return 0, errors.New("chat: bad group key")
	}
	return c.ensureConv(ctx, "group", key, title, members)
}

func (c *Core) ensureConv(ctx context.Context, kind, key, title string, members []int64) (int64, error) {
	tx, err := c.env.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO chat_conv(kind, title, key, created_at) VALUES(?,?,?,?)`,
		kind, title, key, c.env.Now().Unix())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM chat_conv WHERE key=?`, key).Scan(&id); err != nil {
		return 0, err
	}
	for _, p := range members {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO chat_member(conv_id, person_id) VALUES(?,?)`, id, p); err != nil {
			return 0, err
		}
	}
	if n > 0 {
		cv := Conv{ID: id, Kind: kind, Title: title, Key: key, CreatedAt: c.env.Now().Unix()}
		for _, o := range c.env.Policy.OnConversationCreated(ctx, cv) {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO chat_member(conv_id, person_id, mode) VALUES(?,?,?)`, id, o, ModeObserver); err != nil {
				return 0, err
			}
		}
	}
	return id, tx.Commit()
}

// AddObserver lets a person read a conversation without posting. A person who
// already is a member keeps the existing mode. History is visible from the
// start (since_msg_id 0).
func (c *Core) AddObserver(ctx context.Context, convID, personID int64) error {
	_, err := c.env.DB.ExecContext(ctx, `INSERT OR IGNORE INTO chat_member(conv_id, person_id, mode) VALUES(?,?,?)`,
		convID, personID, ModeObserver)
	return err
}

// Conv loads a conversation.
func (c *Core) Conv(ctx context.Context, id int64) (Conv, error) {
	var v Conv
	err := c.env.DB.QueryRowContext(ctx, `SELECT id, kind, title, key, created_at FROM chat_conv WHERE id=?`, id).
		Scan(&v.ID, &v.Kind, &v.Title, &v.Key, &v.CreatedAt)
	return v, err
}

// Member loads the caller's membership of a conversation (nil when none).
func (c *Core) Member(ctx context.Context, convID, personID int64) (*Member, error) {
	m := Member{ConvID: convID, PersonID: personID}
	var closed sql.NullInt64
	err := c.env.DB.QueryRowContext(ctx, `SELECT mode, since_msg_id, last_read_id, closed_at FROM chat_member WHERE conv_id=? AND person_id=?`,
		convID, personID).Scan(&m.Mode, &m.SinceMsgID, &m.LastReadID, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.Closed = closed.Valid
	return &m, nil
}

// CanRead is the membership check every read route builds on: the caller must
// be a member of the conversation (a closed member may still read, an
// observer reads), must not be a disabled person, and the policy must agree.
// The person id always comes from the authenticated Principal, never from a
// request body.
func (c *Core) CanRead(ctx context.Context, p Principal, convID int64) bool {
	if p.PersonID <= 0 || convID <= 0 {
		return false
	}
	var disabled sql.NullInt64
	if err := c.env.DB.QueryRowContext(ctx, `SELECT disabled_at FROM chat_person WHERE id=?`, p.PersonID).Scan(&disabled); err != nil || disabled.Valid {
		return false
	}
	m, err := c.Member(ctx, convID, p.PersonID)
	if err != nil || m == nil {
		return false
	}
	cv, err := c.Conv(ctx, convID)
	if err != nil {
		return false
	}
	return c.env.Policy.CanRead(p, cv, m)
}
