package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

type fakePusher struct {
	mu   sync.Mutex
	sent []int64
}

func (f *fakePusher) Notify(_ context.Context, id int64, _ PushMessage) {
	f.mu.Lock()
	f.sent = append(f.sent, id)
	f.mu.Unlock()
}

type rig struct {
	t      *testing.T
	core   *Core
	mux    *http.ServeMux
	now    atomic.Int64
	pusher *fakePusher
	admin  Person
	a, b   Person
	// conversations
	family, directA, directB, kids int64
}

// newRig has an admin, two children, the family group, each child's direct
// chat with the admin, and a chat between the two children that the admin
// only observes.
func newRig(t *testing.T) *rig {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := &rig{t: t, pusher: &fakePusher{}}
	r.now.Store(1_800_000_000)
	mux := http.NewServeMux()
	env := &Env{DB: db, Now: func() time.Time { return time.Unix(r.now.Load(), 0) }, Pusher: r.pusher,
		Log: nil,
		Authenticate: func(req *http.Request) (Principal, bool) {
			id, err := strconv.ParseInt(req.Header.Get("X-Person"), 10, 64)
			if err != nil {
				return Principal{}, false
			}
			var role string
			if db.QueryRow(`SELECT role FROM chat_person WHERE id=?`, id).Scan(&role) != nil {
				return Principal{}, false
			}
			return Principal{PersonID: id, Role: role, Method: "test"}, true
		}}
	r.core = Register(mux, env)
	r.mux = mux
	ctx := context.Background()
	r.admin = mustPerson(t, r.core, "admin", "", "Admin")
	r.a = mustPerson(t, r.core, "member", "a", "Ayu")
	r.b = mustPerson(t, r.core, "member", "b", "Budi")
	r.family, _ = r.core.EnsureGroup(ctx, "family", "", []int64{r.admin.ID, r.a.ID, r.b.ID})
	r.directA, _ = r.core.EnsureDirect(ctx, r.admin.ID, r.a.ID)
	r.directB, _ = r.core.EnsureDirect(ctx, r.admin.ID, r.b.ID)
	r.kids, _ = r.core.EnsureDirect(ctx, r.a.ID, r.b.ID)
	if err := r.core.AddObserver(ctx, r.kids, r.admin.ID); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) do(as int64, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if as > 0 {
		req.Header.Set("X-Person", strconv.FormatInt(as, 10))
	}
	if method != "GET" {
		req.Header.Set("Origin", "http://"+req.Host)
	}
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req)
	return w
}

func (r *rig) send(as, conv int64, clientID, body string) *httptest.ResponseRecorder {
	return r.do(as, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":%q,"kind":"text","body":%q}`, conv, clientID, body))
}

type sendRes struct {
	Msg MsgView `json:"msg"`
}

func msgOf(t *testing.T, w *httptest.ResponseRecorder) MsgView {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var s sendRes
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	return s.Msg
}

func (r *rig) count(conv int64) int {
	var n int
	r.core.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_msg WHERE conv_id=?`, conv).Scan(&n)
	return n
}

func TestEveryRouteRefusesOutsiders(t *testing.T) {
	r := newRig(t)
	first := msgOf(t, r.send(r.a.ID, r.directA, "client-0001", "hello"))
	type route struct{ method, path, body string }
	routes := []route{
		{"GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.directA), ""},
		{"GET", fmt.Sprintf("/api/chat/msgs?conv=%d&after=0", r.directA), ""},
		{"POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-9999","kind":"text","body":"x"}`, r.directA)},
		{"POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":%d}`, r.directA, first.ID)},
		{"POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, first.ID)},
	}
	for _, rt := range routes {
		for _, who := range []struct {
			name string
			id   int64
		}{{"no auth", 0}, {"child B on child A's direct chat", r.b.ID}} {
			w := r.do(who.id, rt.method, rt.path, rt.body)
			if w.Code != 401 && w.Code != 403 && w.Code != 404 {
				t.Errorf("%s %s as %s: status %d", rt.method, rt.path, who.name, w.Code)
			}
		}
	}
	// A child outside the observer chat: a third child cannot touch the chat of A and B.
	c3 := mustPerson(t, r.core, "member", "c", "Citra")
	for _, rt := range []route{
		{"GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.kids), ""},
		{"POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-7777","kind":"text","body":"x"}`, r.kids)},
	} {
		if w := r.do(c3.ID, rt.method, rt.path, rt.body); w.Code != 404 {
			t.Errorf("outsider %s %s: %d", rt.method, rt.path, w.Code)
		}
	}
	if r.count(r.directA) != 1 {
		t.Fatal("an outsider changed the conversation")
	}
	// me only lists the caller's own conversations.
	w := r.do(r.b.ID, "GET", "/api/chat/me", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), fmt.Sprintf(`"id":%d,`, r.directA)) {
		t.Fatalf("me leaks another chat: %d %s", w.Code, w.Body)
	}
	if w := r.do(0, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("me without auth: %d", w.Code)
	}
}

func TestSenderComesFromTheSessionNotTheBody(t *testing.T) {
	r := newRig(t)
	w := r.do(r.a.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"hi","sender":%d,"senderId":%d,"personId":%d}`,
		r.family, r.b.ID, r.b.ID, r.admin.ID))
	if m := msgOf(t, w); m.Sender != r.a.ID {
		t.Fatalf("sender %d, want %d", m.Sender, r.a.ID)
	}
	// B names A's direct chat in the body: refused, nothing stored there.
	if w := r.send(r.b.ID, r.directA, "client-0002", "sneak"); w.Code != 404 {
		t.Fatalf("status %d", w.Code)
	}
	if r.count(r.directA) != 0 {
		t.Fatal("message landed in someone else's chat")
	}
}

func TestSendIsIdempotentOnClientId(t *testing.T) {
	r := newRig(t)
	m1 := msgOf(t, r.send(r.a.ID, r.family, "client-0001", "once"))
	m2 := msgOf(t, r.send(r.a.ID, r.family, "client-0001", "once"))
	if m1.ID != m2.ID || r.count(r.family) != 1 {
		t.Fatalf("ids %d %d, rows %d", m1.ID, m2.ID, r.count(r.family))
	}
	if m1.ClientID != "client-0001" {
		t.Fatal("the sender should see their client id")
	}
	// Another sender may reuse the same client id.
	m3 := msgOf(t, r.send(r.b.ID, r.family, "client-0001", "other"))
	if m3.ID == m1.ID {
		t.Fatal("client ids are per sender")
	}
}

func TestTenConcurrentRetriesPostOnce(t *testing.T) {
	r := newRig(t)
	var wg sync.WaitGroup
	out := make([]string, 10)
	for i := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := r.send(r.a.ID, r.family, "client-race1", "same")
			out[i] = fmt.Sprintf("%d %s", w.Code, w.Body)
		}()
	}
	wg.Wait()
	for _, o := range out {
		if o != out[0] || !strings.HasPrefix(o, "200 ") {
			t.Fatalf("answers differ: %q vs %q", o, out[0])
		}
	}
	if n := r.count(r.family); n != 1 {
		t.Fatalf("%d rows", n)
	}
	r.pusher.mu.Lock()
	defer r.pusher.mu.Unlock()
	if len(r.pusher.sent) != 2 { // admin and Budi, once each
		t.Fatalf("pushes: %v", r.pusher.sent)
	}
}

func TestOrderingAndPaging(t *testing.T) {
	r := newRig(t)
	var ids []int64
	for i := 0; i < 120; i++ {
		m, _, err := r.core.insertMessage(context.Background(), Message{ConvID: r.family, SenderID: r.admin.ID, Kind: "text", Body: fmt.Sprintf("m%d", i), CreatedAt: 1})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	get := func(as int64, q string) (list []MsgView, more bool) {
		w := r.do(as, "GET", "/api/chat/msgs?conv="+strconv.FormatInt(r.family, 10)+q, "")
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
		var res struct {
			Msgs []MsgView `json:"msgs"`
			More bool      `json:"more"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res.Msgs, res.More
	}
	l, more := get(r.a.ID, "")
	if len(l) != 50 || !more || l[0].ID != ids[70] || l[49].ID != ids[119] {
		t.Fatalf("latest page: %d more=%v", len(l), more)
	}
	l, more = get(r.a.ID, "&before="+strconv.FormatInt(ids[70], 10))
	if len(l) != 50 || !more || l[0].ID != ids[20] || l[49].ID != ids[69] {
		t.Fatalf("before page: %d first=%d", len(l), l[0].ID)
	}
	l, more = get(r.a.ID, "&before="+strconv.FormatInt(ids[20], 10))
	if len(l) != 20 || more || l[0].ID != ids[0] {
		t.Fatalf("oldest page: %d more=%v", len(l), more)
	}
	l, more = get(r.a.ID, "&after="+strconv.FormatInt(ids[100], 10)+"&limit=5")
	if len(l) != 5 || !more || l[0].ID != ids[101] || l[4].ID != ids[105] {
		t.Fatalf("after page: %d", len(l))
	}
	l, _ = get(r.a.ID, "&limit=1000")
	if len(l) != 50 {
		t.Fatalf("limit is capped at 50, got %d", len(l))
	}
	// A late joiner sees history only from since_msg_id.
	late := mustPerson(t, r.core, "member", "late", "Late")
	if _, err := r.core.env.DB.Exec(`INSERT INTO chat_member(conv_id, person_id, since_msg_id) VALUES(?,?,?)`, r.family, late.ID, ids[99]); err != nil {
		t.Fatal(err)
	}
	l, more = get(late.ID, "")
	if len(l) != 20 || more || l[0].ID != ids[100] {
		t.Fatalf("late joiner sees %d from %d", len(l), l[0].ID)
	}
	l, _ = get(late.ID, "&before="+strconv.FormatInt(ids[101], 10))
	if len(l) != 1 || l[0].ID != ids[100] {
		t.Fatalf("late joiner before: %d", len(l))
	}
}

func TestReadMarkOnlyMovesForward(t *testing.T) {
	r := newRig(t)
	var ids []int64
	for i := 0; i < 3; i++ {
		ids = append(ids, msgOf(t, r.send(r.admin.ID, r.directA, fmt.Sprintf("client-%04d", i), "x")).ID)
	}
	read := func(upTo int64) int64 {
		w := r.do(r.a.ID, "POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":%d}`, r.directA, upTo))
		var res struct {
			LastReadID int64 `json:"lastReadId"`
		}
		json.Unmarshal(w.Body.Bytes(), &res)
		if w.Code != 200 {
			t.Fatalf("read: %d", w.Code)
		}
		return res.LastReadID
	}
	var fired int
	r.core.env.OnRead = append(r.core.env.OnRead, func(_, _, _ int64) { fired++ })
	if got := read(ids[1]); got != ids[1] {
		t.Fatalf("got %d", got)
	}
	if got := read(ids[0]); got != ids[1] {
		t.Fatalf("mark moved back to %d", got)
	}
	if got := read(ids[2] + 1000); got != ids[2] {
		t.Fatalf("mark must stop at the newest message, got %d", got)
	}
	if fired != 2 {
		t.Fatalf("OnRead fired %d times", fired)
	}
	var unread int
	row := r.core.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_msg WHERE conv_id=? AND id>?`, r.directA, ids[2])
	row.Scan(&unread)
	if unread != 0 {
		t.Fatal("unread")
	}
}

func TestObserverDoesNotProduceReceipts(t *testing.T) {
	r := newRig(t)
	m := msgOf(t, r.send(r.a.ID, r.kids, "client-0001", "secret"))
	w := r.do(r.admin.ID, "POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":%d}`, r.kids, m.ID))
	if w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	var last int64
	r.core.env.DB.QueryRow(`SELECT last_read_id FROM chat_member WHERE conv_id=? AND person_id=?`, r.kids, r.admin.ID).Scan(&last)
	if last != 0 {
		t.Fatal("observer read mark moved")
	}
	// The observer can read, cannot post, and has no unread count.
	if w := r.do(r.admin.ID, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.kids), ""); w.Code != 200 || !strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("observer read: %d", w.Code)
	}
	if w := r.send(r.admin.ID, r.kids, "client-0002", "no"); w.Code != 403 {
		t.Fatalf("observer post: %d", w.Code)
	}
}

func TestReplyToDeletedOrPurgedIsSafe(t *testing.T) {
	r := newRig(t)
	orig := msgOf(t, r.send(r.a.ID, r.family, "client-0001", "orig"))
	if w := r.do(r.a.ID, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, orig.ID)); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	w := r.do(r.b.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0002","body":"re","replyTo":%d}`, r.family, orig.ID))
	if m := msgOf(t, w); m.ReplyTo != orig.ID {
		t.Fatalf("reply to a tombstone keeps the link, got %d", m.ReplyTo)
	}
	// purged: the row is gone
	r.core.env.DB.Exec(`DELETE FROM chat_msg WHERE id=?`, orig.ID)
	w = r.do(r.b.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0003","body":"re2","replyTo":%d}`, r.family, orig.ID))
	if m := msgOf(t, w); m.ReplyTo != 0 {
		t.Fatalf("reply to a purged message drops the link, got %d", m.ReplyTo)
	}
	// listing a message whose reply target vanished works
	r.core.env.DB.Exec(`UPDATE chat_msg SET reply_to=999999 WHERE client_id='client-0002'`)
	if w := r.do(r.a.ID, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.family), ""); w.Code != 200 {
		t.Fatalf("list: %d", w.Code)
	}
	// a reply across conversations is refused
	other := msgOf(t, r.send(r.admin.ID, r.directB, "client-0004", "private"))
	w = r.do(r.a.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0005","body":"x","replyTo":%d}`, r.family, other.ID))
	if w.Code != 400 {
		t.Fatalf("cross-conversation reply: %d", w.Code)
	}
}

func TestTextLimitAndRateLimit(t *testing.T) {
	r := newRig(t)
	if w := r.send(r.a.ID, r.family, "client-long1", strings.Repeat("a", 2001)); w.Code != 400 {
		t.Fatalf("2001 chars: %d", w.Code)
	}
	if w := r.send(r.a.ID, r.family, "client-long2", strings.Repeat("é", 2000)); w.Code != 200 {
		t.Fatalf("2000 chars: %d", w.Code)
	}
	if w := r.send(r.a.ID, r.family, "client-empty", "   "); w.Code != 400 {
		t.Fatalf("blank: %d", w.Code)
	}
	for i := 1; i < 20; i++ { // 19 more = 20 in the minute
		if w := r.send(r.a.ID, r.family, fmt.Sprintf("client-r%04d", i), "x"); w.Code != 200 {
			t.Fatalf("message %d: %d", i+1, w.Code)
		}
	}
	w := r.send(r.a.ID, r.family, "client-r9999", "x")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("21st message: %d retry-after=%q", w.Code, w.Header().Get("Retry-After"))
	}
	// a retry of an accepted message is not rate limited
	if w := r.send(r.a.ID, r.family, "client-r0001", "x"); w.Code != 200 {
		t.Fatalf("retry of an accepted message: %d", w.Code)
	}
	// another sender is unaffected
	if w := r.send(r.b.ID, r.family, "client-r0001", "x"); w.Code != 200 {
		t.Fatalf("other sender: %d", w.Code)
	}
}

func TestClosedMemberReadOnly(t *testing.T) {
	r := newRig(t)
	msgOf(t, r.send(r.a.ID, r.family, "client-0001", "before"))
	r.core.env.DB.Exec(`UPDATE chat_member SET closed_at=1 WHERE conv_id=? AND person_id=?`, r.family, r.a.ID)
	if w := r.send(r.a.ID, r.family, "client-0002", "after"); w.Code != 403 {
		t.Fatalf("closed member post: %d", w.Code)
	}
	if w := r.do(r.a.ID, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.family), ""); w.Code != 200 || !strings.Contains(w.Body.String(), "before") {
		t.Fatalf("closed member read: %d", w.Code)
	}
}

func TestSenderDeletesWithinWindowOnly(t *testing.T) {
	r := newRig(t)
	m := msgOf(t, r.send(r.a.ID, r.family, "client-0001", "oops"))
	if w := r.do(r.b.ID, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, m.ID)); w.Code != 403 {
		t.Fatalf("someone else's message: %d", w.Code)
	}
	r.now.Add(16 * 60)
	if w := r.do(r.a.ID, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, m.ID)); w.Code != 403 {
		t.Fatalf("after the window: %d", w.Code)
	}
	m2 := msgOf(t, r.send(r.a.ID, r.family, "client-0002", "oops2"))
	w := r.do(r.a.ID, "POST", "/api/chat/delete", fmt.Sprintf(`{"msgId":%d}`, m2.ID))
	got := msgOf(t, w)
	if !got.Deleted || got.Body != "" {
		t.Fatalf("tombstone: %+v", got)
	}
	var body string
	r.core.env.DB.QueryRow(`SELECT body FROM chat_msg WHERE id=?`, m2.ID).Scan(&body)
	if body != "" {
		t.Fatal("the text must be removed from the row")
	}
}

func TestUnsafeMethodsNeedSameOrigin(t *testing.T) {
	r := newRig(t)
	body := fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","body":"x"}`, r.family)
	for name, hdr := range map[string]map[string]string{
		"no origin":      {},
		"foreign origin": {"Origin": "https://evil.example"},
		"null origin":    {"Origin": "null"},
		"cross-site":     {"Sec-Fetch-Site": "cross-site"},
	} {
		req := httptest.NewRequest("POST", "/api/chat/msgs", strings.NewReader(body))
		req.Header.Set("X-Person", strconv.FormatInt(r.a.ID, 10))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		r.mux.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if r.count(r.family) != 0 {
		t.Fatal("a cross-origin post was stored")
	}
	req := httptest.NewRequest("POST", "/api/chat/msgs", strings.NewReader(body))
	req.Header.Set("X-Person", strconv.FormatInt(r.a.ID, 10))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("same-origin without Origin: %d", w.Code)
	}
}

func TestUserCannotPostServerKinds(t *testing.T) {
	r := newRig(t)
	RegisterKind("card", Kind{})
	w := r.do(r.a.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0001","kind":"card","body":"fake approval"}`, r.family))
	if w.Code != 400 {
		t.Fatalf("card kind from a client: %d", w.Code)
	}
	if w := r.do(r.a.ID, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0002","kind":"image","imageId":"abc","body":""}`, r.family)); w.Code != 400 {
		t.Fatalf("image that was never uploaded: %d", w.Code)
	}
}

func TestDisabledPersonIsSignedOut(t *testing.T) {
	r := newRig(t)
	r.core.env.DB.Exec(`UPDATE chat_person SET disabled_at=1 WHERE id=?`, r.a.ID)
	if w := r.do(r.a.ID, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("%d", w.Code)
	}
}

func TestDeleteImageMessageRemovesFilesAndRow(t *testing.T) {
	e := newImgEnv(t, nil)
	j := jpegBytes(t, 16, 16)
	id := e.upload(e.kid1.ID, e.group, j)
	req := httptest.NewRequest("POST", "/api/chat/msgs", strings.NewReader(fmt.Sprintf(`{"conv":%d,"clientId":"client-img1","kind":"image","imageId":%q,"body":"caption"}`, e.group, id)))
	req.Header.Set("X-Person", strconv.FormatInt(e.kid1.ID, 10))
	req.Header.Set("Origin", "http://"+req.Host)
	w := httptest.NewRecorder()
	e.srv.Config.Handler.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("send image: %d %s", w.Code, w.Body)
	}
	msg := msgOf(t, w)
	if r, _ := e.get(e.kid2.ID, "/api/chat/img/"+id); r.StatusCode != 200 {
		t.Fatalf("serve before delete: %d", r.StatusCode)
	}
	delReq := httptest.NewRequest("POST", "/api/chat/delete", strings.NewReader(fmt.Sprintf(`{"msgId":%d}`, msg.ID)))
	delReq.Header.Set("X-Person", strconv.FormatInt(e.kid1.ID, 10))
	delReq.Header.Set("Origin", "http://"+delReq.Host)
	dw := httptest.NewRecorder()
	e.srv.Config.Handler.ServeHTTP(dw, delReq)
	if dw.Code != 200 {
		t.Fatalf("delete: %d %s", dw.Code, dw.Body)
	}
	got := msgOf(t, dw)
	if !got.Deleted || got.ImageID != "" || got.Body != "" {
		t.Fatalf("tombstone: %+v", got)
	}
	s := e.c.images()
	for _, thumb := range []bool{false, true} {
		if _, err := os.Stat(s.path(id, "jpg", thumb)); !os.IsNotExist(err) {
			t.Errorf("file thumb=%v still exists", thumb)
		}
	}
	var imgCount int
	e.c.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_image WHERE id=?`, id).Scan(&imgCount)
	if imgCount != 0 {
		t.Errorf("chat_image row still exists: %d", imgCount)
	}
	if r, _ := e.get(e.kid2.ID, "/api/chat/img/"+id); r.StatusCode != 404 {
		t.Errorf("serve after delete: %d, want 404", r.StatusCode)
	}
}

func TestChatSwitchedOffRefusesMessagesButKeepsMe(t *testing.T) {
	r := newRig(t)
	var off atomic.Bool
	r.core.env.Disabled = off.Load
	if w := r.send(r.a.ID, r.directA, "client-0001", "hi"); w.Code != 201 && w.Code != 200 {
		t.Fatalf("send while on → %d", w.Code)
	}
	off.Store(true)
	for _, rt := range []struct{ method, path, body string }{
		{"POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"client-0002","kind":"text","body":"x"}`, r.directA)},
		{"GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.directA), ""},
		{"POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":1}`, r.directA)},
		{"POST", "/api/chat/delete", `{"id":1}`},
		{"GET", "/ws/chat", ""},
	} {
		w := r.do(r.a.ID, rt.method, rt.path, rt.body)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "chat_disabled") {
			t.Errorf("%s %s while off → %d %s", rt.method, rt.path, w.Code, w.Body.String())
		}
	}
	w := r.do(r.a.ID, "GET", "/api/chat/me", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"chatEnabled":false`) {
		t.Fatalf("me while off → %d %s", w.Code, w.Body.String())
	}
	off.Store(false)
	if w := r.do(r.a.ID, "GET", "/api/chat/me", ""); !strings.Contains(w.Body.String(), `"chatEnabled":true`) {
		t.Fatalf("me while on: %s", w.Body.String())
	}
}
