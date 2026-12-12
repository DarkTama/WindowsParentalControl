package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

type uaKey struct {
	priv *ecdh.PrivateKey
	auth []byte
}

func newUA(t *testing.T) uaKey {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	rand.Read(a)
	return uaKey{k, a}
}

func (u uaKey) p256dh() string {
	return base64.RawURLEncoding.EncodeToString(u.priv.PublicKey().Bytes())
}
func (u uaKey) authStr() string { return base64.RawURLEncoding.EncodeToString(u.auth) }

// decrypt opens an aes128gcm (RFC 8291) body addressed to u.
func (u uaKey) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	if len(body) < 21 {
		t.Fatal("body too short")
	}
	salt := body[:16]
	idlen := int(body[20])
	asPub := body[21 : 21+idlen]
	ct := body[21+idlen:]
	_ = binary.BigEndian.Uint32(body[16:20])
	peer, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := u.priv.ECDH(peer)
	if err != nil {
		t.Fatal(err)
	}
	keyInfo := append(append([]byte("WebPush: info\x00"), u.priv.PublicKey().Bytes()...), asPub...)
	ikm := make([]byte, 32)
	io.ReadFull(hkdf.New(sha256.New, secret, u.auth, keyInfo), ikm)
	cek, nonce := make([]byte, 16), make([]byte, 12)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce)
	blk, _ := aes.NewCipher(cek)
	g, _ := cipher.NewGCM(blk)
	pt, err := g.Open(nil, nonce, ct, nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	pt = bytes.TrimRight(pt, "\x00")
	return pt[:len(pt)-1] // the 0x02 delimiter
}

type received struct {
	header http.Header
	body   []byte
}

type fakePush struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	got    chan received
}

func newFakePush(t *testing.T, status int) *fakePush {
	f := &fakePush{status: status, got: make(chan received, 50)}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.got <- received{r.Header.Clone(), b}
		f.mu.Lock()
		s := f.status
		f.mu.Unlock()
		w.WriteHeader(s)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakePush) setStatus(s int) { f.mu.Lock(); f.status = s; f.mu.Unlock() }

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newService(t *testing.T, db *store.DB, o Options) *Service {
	t.Helper()
	o.DB = db
	if o.AllowEndpoint == nil {
		o.AllowEndpoint = func(*url.URL) bool { return true }
	}
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVAPIDKeysGeneratedOnceAndPersisted(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	k1, err := LoadKeys(db)
	if err != nil || k1.Private == "" || k1.Public == "" {
		t.Fatalf("%v %+v", err, k1)
	}
	db.Close()
	db, _ = store.Open(dir)
	defer db.Close()
	if k2, _ := LoadKeys(db); k2 != k1 {
		t.Fatal("keys changed after reopen")
	}
	// A restored backup copy carries the same keys (they live in server_kv).
	bk, err := store.Backup(db, t.TempDir(), 3)
	if err != nil {
		t.Fatal(err)
	}
	rdir := t.TempDir()
	data, err := os.ReadFile(bk)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(rdir, store.FileName), data, 0o600)
	rdb, err := store.Open(rdir)
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	if k3, _ := LoadKeys(rdb); k3 != k1 {
		t.Fatal("keys changed after restore")
	}
}

func TestPayloadDecryptsAndHasHeaders(t *testing.T) {
	fp := newFakePush(t, 201)
	db := openDB(t)
	s := newService(t, db, Options{})
	ua := newUA(t)
	sub := Subscription{Endpoint: fp.URL + "/send/abc", P256dh: ua.p256dh(), Auth: ua.authStr()}
	msg := []byte(`{"title":"Ibu","body":"halo"}`)
	if err := s.Send(context.Background(), sub, msg); err != nil {
		t.Fatal(err)
	}
	r := <-fp.got
	if r.header.Get("TTL") != "86400" {
		t.Fatalf("TTL %q", r.header.Get("TTL"))
	}
	if a := r.header.Get("Authorization"); len(a) < 10 || a[:5] != "vapid" {
		t.Fatalf("Authorization %q", a)
	}
	if r.header.Get("Content-Encoding") != "aes128gcm" {
		t.Fatalf("Content-Encoding %q", r.header.Get("Content-Encoding"))
	}
	if len(r.body) > 4096 || !bytes.Equal(ua.decrypt(t, r.body), msg) {
		t.Fatal("payload did not decrypt to the message")
	}
}

func TestSubscribeRejectsNonAllowListedEndpoint(t *testing.T) {
	db := openDB(t)
	s, _ := New(Options{DB: db})
	for _, ep := range []string{"http://169.254.169.254/x", "https://internal.test/x", "https://fcm.googleapis.com.evil.test/x", "https://u@fcm.googleapis.com/x", "https://fcm.googleapis.com:8443/x"} {
		if s.Subscribe(context.Background(), 1, "c", ep, "k", "a", false, "") == nil {
			t.Errorf("accepted %s", ep)
		}
	}
	for _, ep := range []string{"https://fcm.googleapis.com/fcm/send/x", "https://updates.push.services.mozilla.com/wpush/v2/x", "https://web.push.apple.com/x", "https://wns2-par02p.notify.windows.com/x"} {
		if err := s.Subscribe(context.Background(), 1, "c", ep, "k", "a", false, ""); err != nil {
			t.Errorf("rejected %s: %v", ep, err)
		}
	}
}

func TestSubscriptionRowsBelongToTheirOwner(t *testing.T) {
	db := openDB(t)
	s := newService(t, db, Options{})
	ctx := context.Background()
	s.Subscribe(ctx, 1, "cred-a", "https://x.test/a", "k", "a", false, "")
	if ok, _ := s.Unsubscribe(ctx, 2, "https://x.test/a"); ok {
		t.Fatal("person 2 removed person 1's subscription")
	}
	if n, _ := s.DeleteByCredential(ctx, "cred-a"); n != 1 {
		t.Fatalf("credential delete removed %d", n)
	}
}

func TestGoneRemovesSubscriptionFiveFailuresDrop(t *testing.T) {
	fp := newFakePush(t, 410)
	db := openDB(t)
	s := newService(t, db, Options{})
	ua := newUA(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx)
	add := func(path string) Subscription {
		if err := s.Subscribe(ctx, 1, "c", fp.URL+path, ua.p256dh(), ua.authStr(), false, ""); err != nil {
			t.Fatal(err)
		}
		subs, _ := s.Subscriptions(ctx, 1)
		for _, x := range subs {
			if x.Endpoint == fp.URL+path {
				return x
			}
		}
		t.Fatal("not stored")
		return Subscription{}
	}
	count := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM chat_push`).Scan(&n)
		return n
	}
	gone := add("/gone")
	s.Enqueue(gone, []byte("x"), false)
	<-fp.got
	waitFor(t, func() bool { return count() == 0 })

	fp.setStatus(500)
	bad := add("/bad")
	for i := 1; i <= 5; i++ {
		s.Enqueue(bad, []byte("x"), false)
		<-fp.got
		if i < 5 {
			want := i
			waitFor(t, func() bool {
				var f int
				db.QueryRow(`SELECT failures FROM chat_push`).Scan(&f)
				return f == want
			})
		}
	}
	waitFor(t, func() bool { return count() == 0 })

	fp.setStatus(201)
	ok := add("/ok")
	s.Enqueue(ok, []byte("x"), false)
	<-fp.got
	waitFor(t, func() bool {
		var ts *int64
		db.QueryRow(`SELECT last_ok_at FROM chat_push`).Scan(&ts)
		return ts != nil
	})
}

func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

func TestBacklogOverflowDropsWithoutBlocking(t *testing.T) {
	db := openDB(t)
	s := newService(t, db, Options{}) // workers not started: nothing drains
	done := make(chan struct{})
	go func() {
		for i := 0; i < 600; i++ {
			s.Enqueue(Subscription{ID: int64(i)}, []byte("x"), false)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Enqueue blocked")
	}
	if s.Queued() != DefaultBacklog || s.Dropped() != 100 {
		t.Fatalf("queued %d dropped %d", s.Queued(), s.Dropped())
	}
}

func TestRotateKeysForcesResubscribe(t *testing.T) {
	db := openDB(t)
	now := time.Unix(1_800_000_000, 0)
	s := newService(t, db, Options{Now: func() time.Time { return now }})
	ctx := context.Background()
	s.Subscribe(ctx, 1, "c", "https://x.test/a", "k", "a", false, "")
	old := s.Keys()
	if s.NeedsResubscribe(ctx, 1, "https://x.test/a") {
		t.Fatal("fresh subscription flagged")
	}
	nk, err := RotateKeys(db, now.Add(time.Hour))
	if err != nil || nk == old {
		t.Fatalf("%v", err)
	}
	if !s.NeedsResubscribe(ctx, 1, "https://x.test/a") {
		t.Fatal("old subscription not flagged")
	}
	s.ReloadKeys()
	if s.Keys() != nk || RotatedAt(db) != now.Add(time.Hour).Unix() {
		t.Fatal("new keys not loaded")
	}
	now = now.Add(2 * time.Hour)
	s.Subscribe(ctx, 1, "c", "https://x.test/a", "k", "a", false, "")
	if s.NeedsResubscribe(ctx, 1, "https://x.test/a") {
		t.Fatal("resubscribed endpoint still flagged")
	}
	if !s.NeedsResubscribe(ctx, 1, "https://x.test/unknown") {
		t.Fatal("unknown endpoint must resubscribe")
	}
}
