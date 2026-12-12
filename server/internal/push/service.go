package push

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

// Values from the plan's Global Constraints.
const (
	DefaultTTL         = 24 * time.Hour
	DefaultWorkers     = 4
	DefaultBacklog     = 500
	DefaultMaxFailures = 5
	maxPerPerson       = 10
	sendTimeout        = 15 * time.Second
)

// ErrGone means the push service no longer knows the subscription (404/410).
var ErrGone = errors.New("push: subscription gone")

// StatusError is any other non-2xx answer of the push service.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("push: service answered %d", e.Code) }

// Subscription is one chat_push row.
type Subscription struct {
	ID           int64
	PersonID     int64
	CredentialID string
	Endpoint     string
	P256dh       string
	Auth         string
	HidePreview  bool
	Failures     int
}

// Options configure a Service. Zero values take the plan's defaults.
type Options struct {
	DB  *store.DB
	Log *slog.Logger
	Now func() time.Time
	// Subscriber is the VAPID contact (a mailto: or https: URL). It is sent to
	// the push service, so it must not be personal data.
	Subscriber string
	Client     *http.Client
	// AllowEndpoint decides which push services may be subscribed. Tests
	// replace it to accept a local server.
	AllowEndpoint func(*url.URL) bool
	TTL           time.Duration
	Workers       int
	Backlog       int
	MaxFailures   int
}

// Service stores subscriptions, signs and encrypts pushes and delivers them
// from a bounded backlog.
type Service struct {
	db            *store.DB
	log           *slog.Logger
	now           func() time.Time
	subscriber    string
	client        *http.Client
	allowEndpoint func(*url.URL) bool
	ttl           time.Duration
	workers       int
	maxFailures   int

	keys    Keys
	backlog chan job

	mu      sync.Mutex
	started bool
	wg      sync.WaitGroup
	dropped int
}

type job struct {
	sub     Subscription
	payload []byte
	urgent  bool
}

// New loads (or creates) the VAPID keys and builds the service. Call Start to
// run the workers.
func New(o Options) (*Service, error) {
	if o.DB == nil {
		return nil, errors.New("push: database is required")
	}
	keys, err := LoadKeys(o.DB)
	if err != nil {
		return nil, err
	}
	s := &Service{
		db: o.DB, log: o.Log, now: o.Now, subscriber: o.Subscriber, client: o.Client,
		allowEndpoint: o.AllowEndpoint, ttl: o.TTL, workers: o.Workers, maxFailures: o.MaxFailures, keys: keys,
	}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.subscriber == "" {
		s.subscriber = "https://localhost"
	}
	if s.client == nil {
		s.client = &http.Client{Timeout: sendTimeout}
	}
	if s.allowEndpoint == nil {
		s.allowEndpoint = DefaultAllowEndpoint
	}
	if s.ttl <= 0 {
		s.ttl = DefaultTTL
	}
	if s.workers <= 0 {
		s.workers = DefaultWorkers
	}
	if s.maxFailures <= 0 {
		s.maxFailures = DefaultMaxFailures
	}
	q := o.Backlog
	if q <= 0 {
		q = DefaultBacklog
	}
	s.backlog = make(chan job, q)
	return s, nil
}

// DefaultAllowEndpoint accepts https endpoints of the browsers' push services.
func DefaultAllowEndpoint(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	switch {
	case h == "fcm.googleapis.com", h == "updates.push.services.mozilla.com":
		return true
	case strings.HasSuffix(h, ".push.apple.com"), strings.HasSuffix(h, ".notify.windows.com"):
		return true
	}
	return false
}

// Keys returns the current VAPID pair. It reads the database each time, so a
// rotation done by `pcserver push rotate-keys` in another process takes effect
// without a restart; the cached pair is the fallback.
func (s *Service) Keys() Keys {
	if k, ok, err := readKeys(s.db); err == nil && ok {
		return k
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys
}

// ReloadKeys re-reads the pair after RotateKeys ran in the same process.
func (s *Service) ReloadKeys() error {
	k, err := LoadKeys(s.db)
	if err == nil {
		s.mu.Lock()
		s.keys = k
		s.mu.Unlock()
	}
	return err
}

// ValidEndpoint reports whether raw is an endpoint the service accepts.
func (s *Service) ValidEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || len(raw) > 1024 {
		return false
	}
	return s.allowEndpoint(u)
}

// Send encrypts payload for the subscription and posts it. A 404 or 410
// returns ErrGone, any other non-2xx a *StatusError.
func (s *Service) Send(ctx context.Context, sub Subscription, payload []byte) error {
	return s.send(ctx, sub, payload, false)
}

func (s *Service) send(ctx context.Context, sub Subscription, payload []byte, urgent bool) error {
	keys := s.Keys()
	urg := webpush.UrgencyNormal
	if urgent {
		urg = webpush.UrgencyHigh
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload,
		&webpush.Subscription{Endpoint: sub.Endpoint, Keys: webpush.Keys{Auth: sub.Auth, P256dh: sub.P256dh}},
		&webpush.Options{
			HTTPClient: s.client, Subscriber: s.subscriber, TTL: int(s.ttl / time.Second), Urgency: urg,
			VAPIDPublicKey: keys.Public, VAPIDPrivateKey: keys.Private,
		})
	if err != nil {
		return errors.New("push: send failed") // the error text can carry the endpoint
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	}
	return &StatusError{Code: resp.StatusCode}
}

// Subscribe stores or refreshes a subscription for a person. The endpoint is
// unique: the same browser subscribing again (also as another person) takes
// the row over and starts with a clean failure count.
func (s *Service) Subscribe(ctx context.Context, personID int64, credentialID, endpoint, p256dh, auth string, hidePreview bool, ua string) error {
	if !s.ValidEndpoint(endpoint) {
		return errors.New("push: endpoint not allowed")
	}
	if p256dh == "" || auth == "" || len(p256dh) > 256 || len(auth) > 64 {
		return errors.New("push: bad keys")
	}
	if len(ua) > 200 {
		ua = ua[:200]
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO chat_push(person_id, credential_id, endpoint, p256dh, auth, hide_preview, ua, created_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(endpoint) DO UPDATE SET person_id=excluded.person_id, credential_id=excluded.credential_id,
		  p256dh=excluded.p256dh, auth=excluded.auth, hide_preview=excluded.hide_preview, ua=excluded.ua,
		  created_at=excluded.created_at, failures=0`,
		personID, credentialID, endpoint, p256dh, auth, b2i(hidePreview), ua, s.now().Unix()); err != nil {
		return err
	}
	// Keep the newest few per person.
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_push WHERE person_id=? AND id NOT IN
		(SELECT id FROM chat_push WHERE person_id=? ORDER BY created_at DESC, id DESC LIMIT ?)`,
		personID, personID, maxPerPerson); err != nil {
		return err
	}
	return tx.Commit()
}

// Unsubscribe removes the person's own subscription; it reports whether a row
// went away. Another person's endpoint is never touched.
func (s *Service) Unsubscribe(ctx context.Context, personID int64, endpoint string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_push WHERE person_id=? AND endpoint=?`, personID, endpoint)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetHidePreview sets the preview preference of every subscription of a person.
func (s *Service) SetHidePreview(ctx context.Context, personID int64, hide bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chat_push SET hide_preview=? WHERE person_id=?`, b2i(hide), personID)
	return err
}

// DeleteByCredential removes what a revoked or logged-out credential
// subscribed. It returns the number of rows removed.
func (s *Service) DeleteByCredential(ctx context.Context, credentialID string) (int64, error) {
	if credentialID == "" {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_push WHERE credential_id=?`, credentialID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Subscriptions lists a person's subscriptions.
func (s *Service) Subscriptions(ctx context.Context, personID int64) ([]Subscription, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, credential_id, endpoint, p256dh, auth, hide_preview, failures
		FROM chat_push WHERE person_id=? ORDER BY id`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subscription
	for rows.Next() {
		var x Subscription
		var hide int
		if err := rows.Scan(&x.ID, &x.PersonID, &x.CredentialID, &x.Endpoint, &x.P256dh, &x.Auth, &hide, &x.Failures); err != nil {
			return nil, err
		}
		x.HidePreview = hide != 0
		out = append(out, x)
	}
	return out, rows.Err()
}

// NeedsResubscribe tells the page to subscribe again: the endpoint is unknown
// or was made before the last key rotation.
func (s *Service) NeedsResubscribe(ctx context.Context, personID int64, endpoint string) bool {
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT created_at FROM chat_push WHERE person_id=? AND endpoint=?`, personID, endpoint).Scan(&created)
	if errors.Is(err, sql.ErrNoRows) {
		return true
	}
	return err == nil && created < RotatedAt(s.db)
}

// Enqueue puts one delivery on the bounded backlog. It never blocks: a full
// queue drops the push (the message is always there in the app) and returns
// false.
func (s *Service) Enqueue(sub Subscription, payload []byte, urgent bool) bool {
	select {
	case s.backlog <- job{sub: sub, payload: payload, urgent: urgent}:
		return true
	default:
		s.mu.Lock()
		s.dropped++
		s.mu.Unlock()
		s.log.Warn("push backlog full, notification dropped")
		return false
	}
}

// Queued is the number of deliveries waiting.
func (s *Service) Queued() int { return len(s.backlog) }

// Dropped counts pushes lost to a full queue.
func (s *Service) Dropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

// Start runs the workers until ctx ends. Calling it twice does nothing.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	for i := 0; i < s.workers; i++ {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case j := <-s.backlog:
					s.deliver(ctx, j)
				}
			}
		}()
	}
}

// Wait returns when every worker has stopped (after the Start context ended).
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) deliver(ctx context.Context, j job) {
	cctx, cancel := context.WithTimeout(ctx, sendTimeout)
	err := s.send(cctx, j.sub, j.payload, j.urgent)
	cancel()
	switch {
	case err == nil:
		s.db.Exec(`UPDATE chat_push SET failures=0, last_ok_at=? WHERE id=?`, s.now().Unix(), j.sub.ID)
	case errors.Is(err, ErrGone):
		s.db.Exec(`DELETE FROM chat_push WHERE id=?`, j.sub.ID)
	case ctx.Err() != nil:
		// shutting down: not the subscription's fault
	default:
		var n int
		s.db.QueryRow(`UPDATE chat_push SET failures=failures+1 WHERE id=? RETURNING failures`, j.sub.ID).Scan(&n)
		if n >= s.maxFailures {
			s.db.Exec(`DELETE FROM chat_push WHERE id=?`, j.sub.ID)
			s.log.Info("push subscription dropped after repeated failures", "sub", j.sub.ID)
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
