package chat

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"

	"github.com/darktama/parentalcontrol/server/internal/push"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

type ua struct {
	priv *ecdh.PrivateKey
	auth []byte
}

func newUA(t *testing.T) ua {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	rand.Read(a)
	return ua{k, a}
}

func (u ua) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	salt, idlen := body[:16], int(body[20])
	asPub, ct := body[21:21+idlen], body[21+idlen:]
	peer, _ := ecdh.P256().NewPublicKey(asPub)
	secret, _ := u.priv.ECDH(peer)
	info := append(append([]byte("WebPush: info\x00"), u.priv.PublicKey().Bytes()...), asPub...)
	ikm := make([]byte, 32)
	io.ReadFull(hkdf.New(sha256.New, secret, u.auth, info), ikm)
	cek, nonce := make([]byte, 16), make([]byte, 12)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce)
	blk, _ := aes.NewCipher(cek)
	g, _ := cipher.NewGCM(blk)
	pt, err := g.Open(nil, nonce, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	pt = bytes.TrimRight(pt, "\x00")
	return pt[:len(pt)-1]
}

type quietPolicy struct {
	DefaultPolicy
	person int64
}

func (q quietPolicy) QuietHours(id int64) (string, string) {
	if id == q.person {
		return "21:30", "06:30"
	}
	return "", ""
}

type presenceFn func(int64) bool

func (f presenceFn) HasVisibleSocket(id int64) bool { return f(id) }

type env struct {
	core     *Core
	svc      *push.Service
	n        *Notifier
	mux      *http.ServeMux
	admin    Person
	kid      Person
	kid2     Person
	conv     int64
	fake     *httptest.Server
	got      chan []byte
	now      time.Time
	who      *Principal
	timers   []func()
	timersMu sync.Mutex
}

func newEnv(t *testing.T, allowAll bool) *env {
	t.Helper()
	e := &env{got: make(chan []byte, 50), now: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)}
	e.fake = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		e.got <- b
		w.WriteHeader(201)
	}))
	t.Cleanup(e.fake.Close)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	allow := push.DefaultAllowEndpoint
	if allowAll {
		allow = func(*url.URL) bool { return true }
	}
	e.svc, err = push.New(push.Options{DB: db, AllowEndpoint: allow})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.svc.Start(ctx)
	e.mux = http.NewServeMux()
	e.who = &Principal{}
	env := &Env{DB: db, Now: func() time.Time { return e.now },
		Authenticate: func(*http.Request) (Principal, bool) { return *e.who, e.who.PersonID != 0 }}
	e.core = Register(e.mux, env)
	e.n = e.core.EnablePush(e.svc)
	e.n.after = func(d time.Duration, f func()) func() bool {
		e.timersMu.Lock()
		e.timers = append(e.timers, f)
		e.timersMu.Unlock()
		return func() bool { return true }
	}
	e.admin = mustPerson(t, e.core, "admin", "", "Ibu")
	e.kid = mustPerson(t, e.core, "child", "s-1", "Budi")
	e.kid2 = mustPerson(t, e.core, "child", "s-2", "Sari")
	e.conv, _ = e.core.EnsureDirect(ctx, e.admin.ID, e.kid.ID)
	return e
}

func (e *env) fireTimers() {
	e.timersMu.Lock()
	ts := e.timers
	e.timers = nil
	e.timersMu.Unlock()
	for _, f := range ts {
		f()
	}
}

// subscribe stores a subscription for the person that points at the fake service.
func (e *env) subscribe(t *testing.T, p Person, hide bool) ua {
	t.Helper()
	u := newUA(t)
	err := e.svc.Subscribe(context.Background(), p.ID, "cred-"+p.DisplayName, e.fake.URL+"/"+p.DisplayName,
		base64.RawURLEncoding.EncodeToString(u.priv.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(u.auth), hide, "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) expectPush(t *testing.T, u ua) map[string]any {
	t.Helper()
	select {
	case b := <-e.got:
		var m map[string]any
		if err := json.Unmarshal(u.decrypt(t, b), &m); err != nil {
			t.Fatal(err)
		}
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("no push arrived")
	}
	return nil
}

func (e *env) expectNoPush(t *testing.T) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	select {
	case <-e.got:
		t.Fatal("unexpected push")
	default:
	}
}

func (e *env) msg(sender int64, kind, body string) Message {
	return Message{ID: 7, ConvID: e.conv, SenderID: sender, Kind: kind, Body: body, CreatedAt: e.now.Unix()}
}

func call(e *env, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

func TestSubscribeRejectsNonAllowListedEndpoint(t *testing.T) {
	e := newEnv(t, false)
	*e.who = Principal{PersonID: e.kid.ID, CredentialID: "c"}
	for _, ep := range []string{"http://169.254.169.254/x", "https://internal.test/x"} {
		w := call(e, "POST", "/api/chat/push/subscribe", `{"endpoint":"`+ep+`","keys":{"p256dh":"k","auth":"a"}}`)
		if w.Code != 400 {
			t.Errorf("%s → %d", ep, w.Code)
		}
	}
	w := call(e, "POST", "/api/chat/push/subscribe", `{"endpoint":"https://fcm.googleapis.com/fcm/send/z","keys":{"p256dh":"k","auth":"a"},"hidePreview":true}`)
	if w.Code != 204 {
		t.Fatalf("good endpoint → %d", w.Code)
	}
	if call(e, "POST", "/api/chat/push/subscribe", "").Code != 415 {
		t.Fatal("a body-less POST must be refused")
	}
}

func TestSubscriptionBelongsToItsOwner(t *testing.T) {
	e := newEnv(t, true)
	*e.who = Principal{PersonID: e.admin.ID, CredentialID: "ca"}
	body := `{"endpoint":"` + e.fake.URL + `/mine","keys":{"p256dh":"k","auth":"a"}}`
	if call(e, "POST", "/api/chat/push/subscribe", body).Code != 204 {
		t.Fatal("subscribe failed")
	}
	*e.who = Principal{PersonID: e.kid.ID, CredentialID: "cb"}
	if w := call(e, "DELETE", "/api/chat/push/subscribe", `{"endpoint":"`+e.fake.URL+`/mine"}`); w.Code != 404 {
		t.Fatalf("other person delete → %d", w.Code)
	}
	*e.who = Principal{PersonID: e.admin.ID, CredentialID: "ca"}
	if w := call(e, "DELETE", "/api/chat/push/subscribe", `{"endpoint":"`+e.fake.URL+`/mine"}`); w.Code != 204 {
		t.Fatalf("owner delete → %d", w.Code)
	}
	*e.who = Principal{}
	if call(e, "GET", "/api/chat/push/key", "").Code != 401 {
		t.Fatal("key must need a caller")
	}
}

func TestCredentialGoneDeletesItsSubscriptions(t *testing.T) {
	e := newEnv(t, true)
	e.subscribe(t, e.kid, false)
	e.subscribe(t, e.admin, false)
	var hooked string
	e.core.env.OnCredentialGone = append(e.core.env.OnCredentialGone, func(id string) { hooked = id })
	e.core.CredentialGone("cred-Budi")
	var n int
	e.core.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_push`).Scan(&n)
	if n != 1 || hooked != "cred-Budi" {
		t.Fatalf("rows %d hook %q", n, hooked)
	}
}

func TestSkipsPushWhenRecipientHasVisibleSocket(t *testing.T) {
	e := newEnv(t, true)
	u := e.subscribe(t, e.kid, false)
	visible := true
	e.n.SetPresence(presenceFn(func(id int64) bool { return id == e.kid.ID && visible }))
	e.core.FireMessage(e.msg(e.admin.ID, "text", "halo"))
	e.fireTimers()
	e.expectNoPush(t)
	visible = false
	e.core.FireMessage(e.msg(e.admin.ID, "text", "halo"))
	e.fireTimers()
	m := e.expectPush(t, u)
	if m["title"] != "Ibu" || m["body"] != "halo" || m["tag"] != "conv-1" || m["convId"] != float64(e.conv) {
		t.Fatalf("%v", m)
	}
}

func TestQuietHoursSuppressChildPushNotAdminCards(t *testing.T) {
	e := newEnv(t, true)
	e.core.env.Policy = quietPolicy{DefaultPolicy{}, e.kid.ID}
	ku, au := e.subscribe(t, e.kid, false), e.subscribe(t, e.admin, false)
	e.now = time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	e.core.FireMessage(e.msg(e.admin.ID, "text", "tidur"))
	e.fireTimers()
	e.expectNoPush(t)
	// a card to the admin (no quiet hours for the admin) is pushed at once, no timer
	e.core.FireMessage(e.msg(e.kid.ID, "card", ""))
	if m := e.expectPush(t, au); m["tag"] != "conv-1" {
		t.Fatalf("%v", m)
	}
	// a card to the child bypasses its quiet hours
	e.core.FireMessage(e.msg(e.admin.ID, "card", ""))
	e.expectPush(t, ku)
	// urgent flag bypasses too
	m := e.msg(e.admin.ID, "text", "penting")
	m.Payload = json.RawMessage(`{"urgent":true}`)
	e.core.FireMessage(m)
	e.expectPush(t, ku)
	// morning: pushed again; the person's own setting beats the policy
	e.now = time.Date(2026, 12, 13, 7, 0, 0, 0, time.UTC)
	e.core.FireMessage(e.msg(e.admin.ID, "text", "pagi"))
	e.fireTimers()
	e.expectPush(t, ku)
	e.core.env.DB.Exec(`INSERT INTO chat_person_pref(person_id, quiet_from, quiet_to) VALUES(?,?,?)`, e.kid.ID, "06:00", "08:00")
	e.core.FireMessage(e.msg(e.admin.ID, "text", "pagi lagi"))
	e.fireTimers()
	e.expectNoPush(t)
}

func TestCoalescesWithin10SecondsPerConversation(t *testing.T) {
	e := newEnv(t, true)
	u := e.subscribe(t, e.kid, false)
	var delay time.Duration
	e.n.after = func(d time.Duration, f func()) func() bool {
		delay = d
		e.timers = append(e.timers, f)
		return func() bool { return true }
	}
	for i := 0; i < 3; i++ {
		e.core.FireMessage(e.msg(e.admin.ID, "text", "satu"))
	}
	if len(e.timers) != 1 || delay != 10*time.Second {
		t.Fatalf("timers %d delay %v", len(e.timers), delay)
	}
	e.fireTimers()
	m := e.expectPush(t, u)
	if m["body"] != "3 pesan baru" || m["tag"] != "conv-1" {
		t.Fatalf("%v", m)
	}
	e.expectNoPush(t)
}

func TestHidePreviewAndImageText(t *testing.T) {
	e := newEnv(t, true)
	shown, hidden := e.subscribe(t, e.kid, false), e.subscribe(t, e.admin, true)
	e.core.FireMessage(e.msg(e.kid.ID, "image", ""))
	e.fireTimers()
	m := e.expectPush(t, hidden)
	if m["body"] != "Buka untuk membaca" || m["title"] != "Pesan baru" {
		t.Fatalf("hidden: %v", m)
	}
	e.core.FireMessage(e.msg(e.admin.ID, "image", ""))
	e.fireTimers()
	if m := e.expectPush(t, shown); m["body"] != "Foto" {
		t.Fatalf("image text: %v", m)
	}
	// prefs route flips the setting for all of the person's subscriptions
	*e.who = Principal{PersonID: e.kid.ID, CredentialID: "c"}
	if call(e, "POST", "/api/chat/push/prefs", `{"hidePreview":true}`).Code != 204 {
		t.Fatal("prefs")
	}
	e.core.FireMessage(e.msg(e.admin.ID, "text", "rahasia"))
	e.fireTimers()
	if m := e.expectPush(t, shown); m["body"] == "rahasia" {
		t.Fatal("preview leaked after hide")
	}
}

func TestSenderNeverPushedToSelf(t *testing.T) {
	e := newEnv(t, true)
	e.subscribe(t, e.admin, false)
	e.core.FireMessage(e.msg(e.admin.ID, "text", "aku"))
	e.fireTimers()
	e.expectNoPush(t)
}

func TestPayloadStaysUnder1KB(t *testing.T) {
	b := pushPayload(PushMessage{Title: strings.Repeat("t", 300), Body: strings.Repeat("b", 3000), Tag: "x", URL: "/", ConvID: 1, MsgID: 2})
	if len(b) > 1024 {
		t.Fatalf("%d bytes", len(b))
	}
}

func TestKeyRouteAndRotation(t *testing.T) {
	e := newEnv(t, true)
	*e.who = Principal{PersonID: e.kid.ID, CredentialID: "c"}
	e.subscribe(t, e.kid, false)
	var out map[string]any
	w := call(e, "GET", "/api/chat/push/key?endpoint="+url.QueryEscape(e.fake.URL+"/Budi"), "")
	json.Unmarshal(w.Body.Bytes(), &out)
	if out["key"] != e.svc.Keys().Public || out["needsResubscribe"] != false {
		t.Fatalf("%v", out)
	}
	push.RotateKeys(e.core.env.DB, e.now.Add(time.Hour))
	e.svc.ReloadKeys()
	w = call(e, "GET", "/api/chat/push/key?endpoint="+url.QueryEscape(e.fake.URL+"/Budi"), "")
	json.Unmarshal(w.Body.Bytes(), &out)
	if out["needsResubscribe"] != true {
		t.Fatalf("%v", out)
	}
}

func TestPushTestSendsOnlyToTheCallersOwnSubscription(t *testing.T) {
	e := newEnv(t, true)
	*e.who = Principal{PersonID: e.admin.ID, CredentialID: "ca"}
	body := `{"endpoint":"` + e.fake.URL + `/mine","keys":{"p256dh":"BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM","auth":"tBHItJI5svbpez7KI4CCXg"}}`
	if call(e, "POST", "/api/chat/push/subscribe", body).Code != 204 {
		t.Fatal("subscribe failed")
	}
	result := func(endpoint string) string {
		w := call(e, "POST", "/api/chat/push/test", `{"endpoint":"`+endpoint+`","title":"T","body":"B"}`)
		if w.Code != 200 {
			t.Fatalf("test → %d", w.Code)
		}
		var out struct{ Result string }
		json.Unmarshal(w.Body.Bytes(), &out)
		return out.Result
	}
	if got := result(e.fake.URL + "/mine"); got != "sent" {
		t.Fatalf("own subscription → %q", got)
	}
	// Another person cannot fire a test at someone else's browser.
	*e.who = Principal{PersonID: e.kid.ID, CredentialID: "cb"}
	if got := result(e.fake.URL + "/mine"); got != "not_subscribed" {
		t.Fatalf("other person's subscription → %q", got)
	}
}
