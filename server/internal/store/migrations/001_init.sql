-- Project 4 initial schema. Times are unix seconds. Secrets are stored as SHA-256 hex.
-- Chat tables (project 5) will use the chat_ prefix.

CREATE TABLE admin_user (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  user_handle BLOB NOT NULL,
  created_at  INTEGER NOT NULL
);

CREATE TABLE passkeys (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  credential_id BLOB NOT NULL UNIQUE,
  name          TEXT NOT NULL DEFAULT '',
  credential    BLOB NOT NULL,          -- serialized webauthn credential (public key, counter, flags)
  created_at    INTEGER NOT NULL,
  last_used_at  INTEGER
);

CREATE TABLE admin_sessions (
  token_hash TEXT PRIMARY KEY,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  remember   INTEGER NOT NULL DEFAULT 0,
  user_agent TEXT NOT NULL DEFAULT '',
  last_ip    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_admin_sessions_expires ON admin_sessions(expires_at);

CREATE TABLE enroll_tokens (
  token_hash TEXT PRIMARY KEY,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at    INTEGER,
  source     TEXT NOT NULL DEFAULT ''   -- admin-invite | pc | admin
);

CREATE TABLE pcs (
  pc_id       TEXT PRIMARY KEY,
  name        TEXT NOT NULL DEFAULT '',
  secret_hash TEXT NOT NULL,
  created_at  INTEGER NOT NULL,
  revoked_at  INTEGER,
  last_seen_at INTEGER
);

CREATE TABLE pair_codes (
  code_hash  TEXT PRIMARY KEY,
  name       TEXT NOT NULL DEFAULT '',
  replace_pc TEXT,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at    INTEGER,
  failures   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE children (
  pc_id TEXT NOT NULL,
  sid   TEXT NOT NULL,
  name  TEXT NOT NULL,
  PRIMARY KEY (pc_id, sid)
);

CREATE TABLE link_tokens (
  token_hash TEXT PRIMARY KEY,
  pc_id      TEXT NOT NULL,
  child_sid  TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at    INTEGER
);
CREATE INDEX idx_link_tokens_child ON link_tokens(pc_id, child_sid, created_at);

CREATE TABLE devices (
  device_id    TEXT PRIMARY KEY,
  pc_id        TEXT NOT NULL,
  child_sid    TEXT NOT NULL,
  key_hash     TEXT NOT NULL UNIQUE,
  name         TEXT NOT NULL DEFAULT '',
  status       TEXT NOT NULL DEFAULT 'active',  -- active | pending | revoked
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER,
  revoked_at   INTEGER
);
CREATE INDEX idx_devices_child ON devices(pc_id, child_sid, status);

CREATE TABLE queue (
  seq         INTEGER PRIMARY KEY AUTOINCREMENT,
  pc_id       TEXT NOT NULL,
  child_sid   TEXT NOT NULL,
  kind        TEXT NOT NULL,
  payload     TEXT NOT NULL,
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL,
  status      TEXT NOT NULL DEFAULT 'queued',  -- queued | applied | dropped
  code        TEXT,
  resolved_at INTEGER
);
CREATE INDEX idx_queue_open ON queue(pc_id, status, seq);

CREATE TABLE audit (
  id     INTEGER PRIMARY KEY AUTOINCREMENT,
  at     INTEGER NOT NULL,
  actor  TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT ''
);
