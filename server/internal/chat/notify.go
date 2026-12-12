package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/darktama/parentalcontrol/server/internal/push"
)

// Push values from the plan's Global Constraints.
const (
	pushCoalesce   = 10 * time.Second
	pushPayloadMax = 1024
	pushBodyMax    = 4 << 10
)

// Presence tells the notifier whether a person is looking at the chat right
// now (a connected socket on a visible page). The hub implements it.
type Presence interface {
	HasVisibleSocket(personID int64) bool
}

// PushTexts are the fixed words of a push. The adapter may replace them.
type PushTexts struct {
	NewMessage   string // body when a kind has no preview
	NewMessages  string // fmt with the count
	Notice       string // title of a message without a sender
	HiddenTitle  string // title when the person hides previews
	HiddenBody   string
	HiddenPlural string
}

// DefaultPushTexts are Indonesian, like the rest of the app's server text.
func DefaultPushTexts() PushTexts {
	return PushTexts{
		NewMessage: "Pesan baru", NewMessages: "%d pesan baru", Notice: "Pemberitahuan",
		HiddenTitle: "Pesan baru", HiddenBody: "Buka untuk membaca",
	}
}

// Notifier decides which recipients of a message get a push and hands the
// result to the Pusher. It is registered as an OnMessage hook by EnablePush.
// Notifier is itself a Pusher that delivers through push.Service.
type Notifier struct {
	c     *Core
	svc   *push.Service
	texts PushTexts

	mu       sync.Mutex
	presence Presence
	pending  map[pendKey]*pendVal
	// after schedules the coalescing flush; tests replace it.
	after func(time.Duration, func()) func() bool
}

type pendKey struct{ person, conv int64 }

type pendVal struct {
	count int
	last  Message
	stop  func() bool
}

// EnablePush wires web push into the core: subscription routes start working,
// OnMessage feeds the notifier and (unless the Env brought its own Pusher) the
// notifier delivers through svc.
func (c *Core) EnablePush(svc *push.Service) *Notifier {
	n := &Notifier{
		c: c, svc: svc, texts: DefaultPushTexts(), pending: map[pendKey]*pendVal{},
		after: func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop },
	}
	c.notifier = n
	if h := c.Hub(); h != nil {
		n.SetPresence(h)
	}
	if c.env.Pusher == nil {
		c.env.Pusher = n
	}
	c.env.OnMessage = append(c.env.OnMessage, n.HandleMessage)
	return n
}

// Notifier returns the notifier, nil before EnablePush.
func (c *Core) Notifier() *Notifier { return c.notifier }

// SetPresence tells the notifier who has a visible socket (the hub, Task 10).
func (n *Notifier) SetPresence(p Presence) {
	n.mu.Lock()
	n.presence = p
	n.mu.Unlock()
}

// SetTexts replaces the fixed words of a push.
func (n *Notifier) SetTexts(t PushTexts) {
	n.mu.Lock()
	n.texts = t
	n.mu.Unlock()
}

// CredentialGone is called (through the family layer) when a credential is
// revoked or logged out. It deletes that credential's push subscriptions and
// runs the OnCredentialGone hooks.
func (c *Core) CredentialGone(credentialID string) {
	if credentialID == "" {
		return
	}
	c.env.DB.Exec(`DELETE FROM chat_push WHERE credential_id=?`, credentialID)
	for _, h := range c.env.OnCredentialGone {
		h(credentialID)
	}
}

type pushFlags struct {
	Urgent bool `json:"urgent"`
}

func isUrgent(m Message) bool {
	if m.Kind == "card" {
		return true
	}
	var f pushFlags
	if len(m.Payload) > 0 && json.Unmarshal(m.Payload, &f) == nil {
		return f.Urgent
	}
	return false
}

// HandleMessage is the OnMessage hook. For every participant except the
// sender it checks presence and quiet hours, then pushes at once (urgent) or
// folds the message into the 10 s window of that conversation.
func (n *Notifier) HandleMessage(m Message) {
	if m.DeletedAt != 0 {
		return
	}
	rows, err := n.c.env.DB.Query(`SELECT m.person_id FROM chat_member m JOIN chat_person p ON p.id=m.person_id
		WHERE m.conv_id=? AND m.mode=? AND m.closed_at IS NULL AND p.disabled_at IS NULL AND m.person_id<>?`,
		m.ConvID, ModeParticipant, m.SenderID)
	if err != nil {
		return
	}
	var people []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			people = append(people, id)
		}
	}
	rows.Close()
	urgent := isUrgent(m)
	n.mu.Lock()
	pres := n.presence
	n.mu.Unlock()
	for _, id := range people {
		if pres != nil && pres.HasVisibleSocket(id) {
			continue
		}
		if !urgent && n.quiet(id) {
			continue
		}
		if urgent {
			n.deliver(id, m, 1)
			continue
		}
		n.fold(id, m)
	}
}

func (n *Notifier) fold(person int64, m Message) {
	k := pendKey{person, m.ConvID}
	n.mu.Lock()
	defer n.mu.Unlock()
	if v, ok := n.pending[k]; ok {
		v.count++
		v.last = m
		return
	}
	v := &pendVal{count: 1, last: m}
	n.pending[k] = v
	v.stop = n.after(pushCoalesce, func() { n.flush(k) })
}

func (n *Notifier) flush(k pendKey) {
	n.mu.Lock()
	v := n.pending[k]
	delete(n.pending, k)
	n.mu.Unlock()
	if v != nil {
		n.deliver(k.person, v.last, v.count)
	}
}

// FlushAll delivers every folded window now (shutdown and tests).
func (n *Notifier) FlushAll() {
	n.mu.Lock()
	keys := make([]pendKey, 0, len(n.pending))
	for k, v := range n.pending {
		keys = append(keys, k)
		if v.stop != nil {
			v.stop()
		}
	}
	n.mu.Unlock()
	for _, k := range keys {
		n.flush(k)
	}
}

func (n *Notifier) deliver(person int64, last Message, count int) {
	n.mu.Lock()
	t := n.texts
	n.mu.Unlock()
	title := t.Notice
	if last.SenderID != 0 {
		var name string
		if n.c.env.DB.QueryRow(`SELECT display_name FROM chat_person WHERE id=?`, last.SenderID).Scan(&name) == nil && name != "" {
			title = name
		}
	}
	body := t.NewMessage
	if count > 1 {
		body = fmt.Sprintf(t.NewMessages, count)
	} else if k, ok := LookupKind(last.Kind); ok && k.PushText != nil {
		if s := k.PushText(last); strings.TrimSpace(s) != "" {
			body = s
		}
	}
	pm := PushMessage{Title: title, Body: body, Tag: fmt.Sprintf("conv-%d", last.ConvID),
		URL: fmt.Sprintf("/?conv=%d", last.ConvID), ConvID: last.ConvID, MsgID: last.ID, Urgent: isUrgent(last)}
	if p := n.c.env.Pusher; p != nil {
		p.Notify(context.Background(), person, pm)
	}
}

// Notify delivers to every subscription of a person; it makes Notifier a
// Pusher. A subscription that hides previews gets the neutral text.
func (n *Notifier) Notify(ctx context.Context, personID int64, m PushMessage) {
	subs, err := n.svc.Subscriptions(ctx, personID)
	if err != nil {
		return
	}
	n.mu.Lock()
	t := n.texts
	n.mu.Unlock()
	for _, s := range subs {
		pm := m
		if s.HidePreview {
			pm.Title, pm.Body = t.HiddenTitle, t.HiddenBody
		}
		n.svc.Enqueue(s, pushPayload(pm), m.Urgent)
	}
}

type wirePush struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	Tag    string `json:"tag"`
	URL    string `json:"url"`
	ConvID int64  `json:"convId"`
	MsgID  int64  `json:"msgId"`
}

// pushPayload encodes the payload and trims the body until it fits 1 KB.
func pushPayload(m PushMessage) []byte {
	w := wirePush{m.Title, m.Body, m.Tag, m.URL, m.ConvID, m.MsgID}
	for {
		b, _ := json.Marshal(w)
		if len(b) <= pushPayloadMax || (w.Body == "" && utf8.RuneCountInString(w.Title) < 2) {
			return b
		}
		if w.Body != "" {
			r := []rune(w.Body)
			w.Body = string(r[:len(r)*3/4])
			continue
		}
		r := []rune(w.Title)
		w.Title = string(r[:len(r)/2])
	}
}

// quiet reports whether the person is inside quiet hours now. The person's own
// setting wins; the policy supplies the default.
func (n *Notifier) quiet(person int64) bool {
	var from, to sql.NullString
	n.c.env.DB.QueryRow(`SELECT quiet_from, quiet_to FROM chat_person_pref WHERE person_id=?`, person).Scan(&from, &to)
	f, t := from.String, to.String
	if f == "" || t == "" {
		f, t = n.c.env.Policy.QuietHours(person)
	}
	return inQuietHours(n.c.env.Now(), f, t)
}

func parseHM(s string) (int, bool) {
	var h, m int
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	if _, err := fmt.Sscanf(s, "%02d:%02d", &h, &m); err != nil || h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// inQuietHours: from inclusive, to exclusive, and a window may wrap midnight.
func inQuietHours(now time.Time, from, to string) bool {
	f, ok1 := parseHM(from)
	t, ok2 := parseHM(to)
	if !ok1 || !ok2 || f == t {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if f < t {
		return cur >= f && cur < t
	}
	return cur >= f || cur < t
}

// ---- routes ----

func init() {
	addRoutes(func(mux *http.ServeMux, c *Core) {
		mux.HandleFunc("GET /api/chat/push/key", c.pushKey)
		mux.HandleFunc("POST /api/chat/push/subscribe", c.pushSubscribe)
		mux.HandleFunc("DELETE /api/chat/push/subscribe", c.pushUnsubscribe)
		mux.HandleFunc("POST /api/chat/push/prefs", c.pushPrefs)
		mux.HandleFunc("POST /api/chat/push/test", c.pushTest)
	})
}

// pushCaller authenticates and checks the request can be a same-site JSON call.
func (c *Core) pushCaller(w http.ResponseWriter, r *http.Request, body any) (Principal, bool) {
	p, ok := c.env.Authenticate(r)
	if !ok || p.PersonID <= 0 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return Principal{}, false
	}
	if p.NeedsPin {
		fail(w, http.StatusLocked, "pin_required")
		return Principal{}, false
	}
	if c.notifier == nil {
		http.Error(w, "push is not enabled", http.StatusServiceUnavailable)
		return Principal{}, false
	}
	if body != nil {
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			http.Error(w, "json required", http.StatusUnsupportedMediaType)
			return Principal{}, false
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, pushBodyMax))
		if err := dec.Decode(body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return Principal{}, false
		}
	}
	return p, true
}

func (c *Core) pushKey(w http.ResponseWriter, r *http.Request) {
	p, ok := c.pushCaller(w, r, nil)
	if !ok {
		return
	}
	svc := c.notifier.svc
	out := map[string]any{"key": svc.Keys().Public, "rotatedAt": push.RotatedAt(c.env.DB)}
	if ep := r.URL.Query().Get("endpoint"); ep != "" {
		out["needsResubscribe"] = svc.NeedsResubscribe(r.Context(), p.PersonID, ep)
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *Core) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		HidePreview bool `json:"hidePreview"`
	}
	p, ok := c.pushCaller(w, r, &in)
	if !ok {
		return
	}
	// The person and credential come from the session, never from the body.
	if err := c.notifier.svc.Subscribe(r.Context(), p.PersonID, p.CredentialID, in.Endpoint, in.Keys.P256dh, in.Keys.Auth,
		in.HidePreview, r.UserAgent()); err != nil {
		http.Error(w, "bad subscription", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Core) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	p, ok := c.pushCaller(w, r, &in)
	if !ok {
		return
	}
	gone, err := c.notifier.svc.Unsubscribe(r.Context(), p.PersonID, in.Endpoint)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	if !gone {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Core) pushPrefs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HidePreview bool `json:"hidePreview"`
	}
	p, ok := c.pushCaller(w, r, &in)
	if !ok {
		return
	}
	if err := c.notifier.svc.SetHidePreview(r.Context(), p.PersonID, in.HidePreview); err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pushTest sends one notification to this browser's own subscription, now, and
// says what the push service answered, so "notifications don't arrive" can be
// told apart from "the phone hides them". Only the caller's own subscription.
func (c *Core) pushTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint string `json:"endpoint"`
		Title    string `json:"title"`
		Body     string `json:"body"`
	}
	p, ok := c.pushCaller(w, r, &in)
	if !ok {
		return
	}
	subs, err := c.notifier.svc.Subscriptions(r.Context(), p.PersonID)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	var sub *push.Subscription
	for i := range subs {
		if subs[i].Endpoint == in.Endpoint {
			sub = &subs[i]
		}
	}
	if sub == nil {
		writeJSON(w, http.StatusOK, map[string]string{"result": "not_subscribed"})
		return
	}
	clip := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			return string(r[:n])
		}
		return s
	}
	payload := pushPayload(PushMessage{Title: clip(in.Title, 80), Body: clip(in.Body, 200), Tag: "pcchat-test", URL: "/"})
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result := "sent"
	switch err := c.notifier.svc.Send(ctx, *sub, payload); {
	case err == nil:
	case errors.Is(err, push.ErrGone):
		result = "gone"
		c.notifier.svc.Unsubscribe(r.Context(), p.PersonID, sub.Endpoint)
	default:
		result = "failed"
	}
	writeJSON(w, http.StatusOK, map[string]string{"result": result})
}
