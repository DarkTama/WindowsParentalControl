package auth

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/darktama/parentalcontrol/server/internal/app"
)

// Handler is an RPC the PC can call on the VPS over the tunnel.
type Handler func(ctx context.Context, args json.RawMessage) (any, error)

// ErrLastPasskey is returned when removing the only passkey would lock the parent out.
var ErrLastPasskey = errors.New("last_passkey")

// ErrNotFound is returned when the passkey id is unknown.
var ErrNotFound = errors.New("not_found")

// PasskeyInfo is one row of passkeys.list. ID is the base64url credential id.
type PasskeyInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt,omitempty"`
}

// RPCHandlers returns the ops the VPS answers for the PC: passkeys.list,
// passkeys.remove and enroll.create. The tunnel registers them by name.
func RPCHandlers(d app.Deps) map[string]Handler {
	return map[string]Handler{
		"passkeys.list": func(ctx context.Context, _ json.RawMessage) (any, error) {
			return ListPasskeys(ctx, d)
		},
		"passkeys.remove": func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(args, &a); err != nil || a.ID == "" {
				return nil, errors.New("bad_args")
			}
			return map[string]bool{"ok": true}, RemovePasskey(ctx, d, a.ID)
		},
		"enroll.create": func(ctx context.Context, _ json.RawMessage) (any, error) {
			return EnrolFromPC(ctx, d, "admin")
		},
	}
}

// EnrolFromPC creates an enrolment link for a caller the tunnel already authenticated. source is
// "pc" (the elevated setup app, bearer secret) or "admin" (a signed-in admin through the RPC).
// This is what tunnel.EnrolHook is set to (with source "pc").
func EnrolFromPC(ctx context.Context, d app.Deps, source string) (map[string]string, error) {
	tok, err := NewEnrolToken(d, source)
	if err != nil {
		return nil, err
	}
	return map[string]string{"url": EnrolURL(d.Cfg.Origin, tok)}, nil
}

// ListPasskeys returns every passkey, oldest first.
func ListPasskeys(ctx context.Context, d app.Deps) ([]PasskeyInfo, error) {
	rows, err := d.DB.QueryContext(ctx, `SELECT credential_id, name, created_at, COALESCE(last_used_at,0) FROM passkeys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PasskeyInfo{}
	for rows.Next() {
		var id []byte
		var p PasskeyInfo
		if err := rows.Scan(&id, &p.Name, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		p.ID = base64.RawURLEncoding.EncodeToString(id)
		out = append(out, p)
	}
	return out, rows.Err()
}

// RemovePasskey deletes one passkey and every admin session (a lost phone must not stay signed in).
// The last passkey cannot be removed.
func RemovePasskey(ctx context.Context, d app.Deps, id string) error {
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return ErrNotFound
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM passkeys`).Scan(&n); err != nil {
		return err
	}
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM passkeys WHERE credential_id=?`, raw).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if n <= 1 {
		return ErrLastPasskey
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM passkeys WHERE credential_id=?`, raw); err != nil {
		return err
	}
	var sessHashes []string
	if rows, err := tx.QueryContext(ctx, `SELECT token_hash FROM admin_sessions`); err == nil {
		for rows.Next() {
			var h string
			if rows.Scan(&h) == nil && h != "" {
				sessHashes = append(sessHashes, h)
			}
		}
		rows.Close()
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM admin_sessions`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, h := range sessHashes {
		credentialGone(ctx, d, h)
	}
	credentialGone(ctx, d, id)
	audit(d, "admin", "passkey.remove", "")
	return nil
}
