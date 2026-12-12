package push

import (
	"database/sql"
	"errors"
	"strconv"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

// server_kv names. The VAPID pair lives in the database, not in a file, so a
// restored backup keeps the same keys and existing subscriptions keep working.
const (
	kvPrivate   = "vapid_private"
	kvPublic    = "vapid_public"
	kvRotatedAt = "push_rotated_at"
)

// Keys is the VAPID key pair, base64url as webpush-go uses it.
type Keys struct {
	Private string
	Public  string
}

// LoadKeys returns the stored key pair and generates it on first use. Two
// callers racing on a fresh database both end up with the same pair.
func LoadKeys(db *store.DB) (Keys, error) {
	if k, ok, err := readKeys(db); err != nil || ok {
		return k, err
	}
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return Keys{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return Keys{}, err
	}
	defer tx.Rollback()
	for k, v := range map[string]string{kvPrivate: priv, kvPublic: pub} {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO server_kv(k, v) VALUES(?,?)`, k, v); err != nil {
			return Keys{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Keys{}, err
	}
	k, ok, err := readKeys(db)
	if err == nil && !ok {
		err = errors.New("push: keys vanished after insert")
	}
	return k, err
}

func readKeys(db *store.DB) (Keys, bool, error) {
	var k Keys
	err1 := db.QueryRow(`SELECT v FROM server_kv WHERE k=?`, kvPrivate).Scan(&k.Private)
	err2 := db.QueryRow(`SELECT v FROM server_kv WHERE k=?`, kvPublic).Scan(&k.Public)
	if errors.Is(err1, sql.ErrNoRows) || errors.Is(err2, sql.ErrNoRows) {
		return Keys{}, false, nil
	}
	if err1 != nil {
		return Keys{}, false, err1
	}
	return k, err2 == nil, err2
}

// RotateKeys replaces the key pair and records the moment. Every subscription
// made before it needs a new subscribe (the old ones were made for the old
// public key); the page asks NeedsResubscribe when it opens.
func RotateKeys(db *store.DB, now time.Time) (Keys, error) {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return Keys{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return Keys{}, err
	}
	defer tx.Rollback()
	for k, v := range map[string]string{kvPrivate: priv, kvPublic: pub, kvRotatedAt: strconv.FormatInt(now.Unix(), 10)} {
		if _, err := tx.Exec(`INSERT INTO server_kv(k, v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v); err != nil {
			return Keys{}, err
		}
	}
	return Keys{Private: priv, Public: pub}, tx.Commit()
}

// RotatedAt is the unix time of the last rotation, 0 when never rotated.
func RotatedAt(db *store.DB) int64 {
	var v string
	if db.QueryRow(`SELECT v FROM server_kv WHERE k=?`, kvRotatedAt).Scan(&v) != nil {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}
