package chat

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

func newTestCore(t *testing.T, policy Policy) *Core {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	env := &Env{DB: db, Now: func() time.Time { return time.Unix(1_800_000_000, 0) }, Policy: policy}
	return Register(http.NewServeMux(), env)
}

func mustPerson(t *testing.T, c *Core, role, ref, name string) Person {
	t.Helper()
	p, err := c.EnsurePerson(context.Background(), role, ref, name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEnsureDirectIsIdempotentAndSymmetric(t *testing.T) {
	c := newTestCore(t, nil)
	ctx := context.Background()
	a := mustPerson(t, c, "admin", "", "A")
	b := mustPerson(t, c, "member", "x", "B")
	id1, err := c.EnsureDirect(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := c.EnsureDirect(ctx, b.ID, a.ID)
	if err != nil || id1 != id2 {
		t.Fatalf("got %d and %d (%v)", id1, id2, err)
	}
	var convs, members int
	c.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_conv`).Scan(&convs)
	c.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_member WHERE conv_id=?`, id1).Scan(&members)
	if convs != 1 || members != 2 {
		t.Fatalf("conversations %d, members %d", convs, members)
	}
	if _, err := c.EnsureDirect(ctx, a.ID, a.ID); err == nil {
		t.Fatal("a direct chat with oneself must fail")
	}
}

// observerPolicy adds person 1 as an observer of every new conversation.
type observerPolicy struct {
	DefaultPolicy
	observer int64
}

func (o observerPolicy) OnConversationCreated(context.Context, Conv) []int64 { return []int64{o.observer} }

func TestCanReadOnlyMembers(t *testing.T) {
	c := newTestCore(t, nil)
	ctx := context.Background()
	a := mustPerson(t, c, "admin", "", "A")
	b := mustPerson(t, c, "member", "b", "B")
	out := mustPerson(t, c, "member", "o", "Outsider")
	obs := mustPerson(t, c, "member", "s", "Watcher")
	conv, err := c.EnsureDirect(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	pr := func(p Person) Principal { return Principal{PersonID: p.ID, Role: p.Role} }
	if !c.CanRead(ctx, pr(a), conv) || !c.CanRead(ctx, pr(b), conv) {
		t.Fatal("members must read")
	}
	if c.CanRead(ctx, pr(out), conv) {
		t.Fatal("outsider must not read")
	}
	if c.CanRead(ctx, Principal{PersonID: 0}, conv) || c.CanRead(ctx, pr(a), 9999) {
		t.Fatal("unknown person or conversation must not read")
	}
	if err := c.AddObserver(ctx, conv, obs.ID); err != nil {
		t.Fatal(err)
	}
	if !c.CanRead(ctx, pr(obs), conv) {
		t.Fatal("observer must read")
	}
	if _, err := c.env.DB.Exec(`UPDATE chat_member SET closed_at=1 WHERE conv_id=? AND person_id=?`, conv, b.ID); err != nil {
		t.Fatal(err)
	}
	if !c.CanRead(ctx, pr(b), conv) {
		t.Fatal("a closed member keeps read access")
	}
	m, _ := c.Member(ctx, conv, b.ID)
	if c.env.Policy.CanPost(pr(b), Conv{}, m) {
		t.Fatal("a closed member must not post")
	}
	if _, err := c.env.DB.Exec(`UPDATE chat_person SET disabled_at=1 WHERE id=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if c.CanRead(ctx, pr(a), conv) {
		t.Fatal("a disabled person must not read")
	}
}

func TestPolicyObserversOnNewConversation(t *testing.T) {
	c := newTestCore(t, nil)
	ctx := context.Background()
	a := mustPerson(t, c, "admin", "", "A")
	b := mustPerson(t, c, "member", "b", "B")
	d := mustPerson(t, c, "member", "d", "D")
	c.env.Policy = observerPolicy{observer: a.ID}
	conv, err := c.EnsureDirect(ctx, b.ID, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !c.CanRead(ctx, Principal{PersonID: a.ID}, conv) {
		t.Fatal("the policy's observer must read a new conversation")
	}
	m, _ := c.Member(ctx, conv, a.ID)
	if m == nil || m.Mode != ModeObserver {
		t.Fatalf("member %+v", m)
	}
}
