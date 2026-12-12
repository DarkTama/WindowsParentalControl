-- Project 5: family chat. Times are unix seconds.
-- chat_* tables belong to the generic chat core, fam_* to the parental layer.

-- ===== generic core =====
CREATE TABLE chat_person (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  role TEXT NOT NULL,                 -- 'admin' | 'child' | 'member'
  display_name TEXT NOT NULL,
  ref TEXT,                           -- opaque to the core; the family layer stores the child's SID here
  created_at INTEGER NOT NULL,
  disabled_at INTEGER,                -- child removed on the PC, member removed by the admin
  UNIQUE (role, ref)
);
CREATE TABLE chat_conv (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL,                 -- 'group' | 'direct' (between any two persons)
  title TEXT NOT NULL DEFAULT '',
  key TEXT NOT NULL UNIQUE,           -- idempotent creation: 'family' or 'direct:<minId>:<maxId>'
  created_at INTEGER NOT NULL
);
CREATE TABLE chat_member (
  conv_id INTEGER NOT NULL,
  person_id INTEGER NOT NULL,
  mode TEXT NOT NULL DEFAULT 'participant',   -- 'participant' | 'observer' (reads, does not post, gets no read receipt)
  since_msg_id INTEGER NOT NULL DEFAULT 0,    -- a person added later sees history from here
  last_read_id INTEGER NOT NULL DEFAULT 0,
  closed_at INTEGER,                          -- left or removed: read-only until retention
  PRIMARY KEY (conv_id, person_id)
);
CREATE TABLE chat_msg (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  conv_id INTEGER NOT NULL,
  sender_id INTEGER,                  -- chat_person.id; NULL for system messages
  kind TEXT NOT NULL,                 -- 'text' | 'image' | registered kinds ('card', 'system', later 'call')
  body TEXT NOT NULL DEFAULT '',      -- plain text, <= 2000 chars
  payload TEXT,                       -- JSON owned by the kind (a card's id and snapshot, for example)
  reply_to INTEGER,                   -- may point at a deleted or purged row; the client shows a placeholder
  image_id TEXT,
  client_id TEXT,                     -- idempotency key from the sender
  created_at INTEGER NOT NULL,
  deleted_at INTEGER, deleted_by INTEGER,     -- tombstone: body, payload and image removed, row kept
  UNIQUE (sender_id, client_id)
);
CREATE INDEX chat_msg_conv ON chat_msg(conv_id, id);
CREATE INDEX chat_msg_created ON chat_msg(created_at);   -- retention scan
CREATE TABLE chat_image (
  id TEXT PRIMARY KEY,                -- 128-bit random, hex
  conv_id INTEGER, uploader_id INTEGER NOT NULL,
  mime TEXT NOT NULL, bytes INTEGER NOT NULL, thumb_bytes INTEGER NOT NULL,
  w INTEGER NOT NULL, h INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  attached_at INTEGER,                -- NULL until a message uses it; orphans are removed after 1 h
  client_id TEXT                      -- upload idempotency key from the sender; a retry returns the same image
);
CREATE UNIQUE INDEX chat_image_client ON chat_image(uploader_id, client_id) WHERE client_id IS NOT NULL;
CREATE TABLE chat_push (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL,
  credential_id TEXT NOT NULL,        -- the device or session that subscribed; removing it removes this row
  endpoint TEXT NOT NULL UNIQUE, p256dh TEXT NOT NULL, auth TEXT NOT NULL,
  hide_preview INTEGER NOT NULL DEFAULT 0,
  ua TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL,
  last_ok_at INTEGER, failures INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE chat_person_pref (
  person_id INTEGER PRIMARY KEY,
  quiet_from TEXT, quiet_to TEXT,     -- 'HH:MM' in PCS_TZ
  pin_hash TEXT, pin_set_at INTEGER, pin_fails INTEGER NOT NULL DEFAULT 0, pin_locked_until INTEGER
);
CREATE TABLE server_kv (k TEXT PRIMARY KEY, v TEXT NOT NULL);   -- VAPID keys, retention months, templates

-- ===== parental layer (family adapter) =====
CREATE TABLE fam_card (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  msg_id INTEGER NOT NULL UNIQUE,     -- the chat_msg (kind 'card') that shows it
  child_person_id INTEGER NOT NULL,
  kind TEXT NOT NULL,                 -- 'extra_time' | 'schedule' | 'day_off' | 'turn' | 'link'
  ref_kind TEXT NOT NULL,             -- 'grace' | 'turn' | 'link'
  ref_id TEXT,                        -- the PC's request id, or the VPS device id for 'link'
  queue_seq INTEGER,                  -- set when the ask was queued while the PC was off
  state TEXT NOT NULL,                -- 'queued' | 'pending' | 'approved' | 'partial' | 'declined' | 'cancelled' | 'expired' | 'dropped'
  payload TEXT NOT NULL,              -- JSON: minutes, reason, targetDate, window, decidedMinutes, declineReason...
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
  UNIQUE (ref_kind, ref_id)
);
CREATE TABLE fam_snapshot (pc_id TEXT PRIMARY KEY, json TEXT NOT NULL, as_of INTEGER NOT NULL);
CREATE TABLE fam_ask_dedupe (        -- a retried ask (from the phone's outbox) returns the first answer
  person_id INTEGER NOT NULL, client_id TEXT NOT NULL,
  status INTEGER NOT NULL, response TEXT NOT NULL, created_at INTEGER NOT NULL,
  PRIMARY KEY (person_id, client_id)
);   -- rows older than 48 h are deleted by the retention job (hook OnPurge sweep)

-- ===== existing tables, additive =====
ALTER TABLE devices  ADD COLUMN kind TEXT NOT NULL DEFAULT 'phone';   -- 'phone' | 'pc'
ALTER TABLE devices  ADD COLUMN expires_at INTEGER;                   -- 'pc' sessions only
ALTER TABLE devices  ADD COLUMN person_id INTEGER;                    -- backfilled from child_sid
ALTER TABLE passkeys ADD COLUMN person_id INTEGER;                    -- backfilled with the admin person

-- ===== backfill (a no-op on an empty database) =====
-- The admin person exists once the first passkey was enrolled (admin_user row).
INSERT INTO chat_person(role, display_name, ref, created_at)
  SELECT 'admin', 'Orang tua', NULL, strftime('%s','now') FROM admin_user LIMIT 1;
UPDATE passkeys SET person_id = (SELECT id FROM chat_person WHERE role='admin' ORDER BY id LIMIT 1)
  WHERE EXISTS (SELECT 1 FROM chat_person WHERE role='admin');

-- One child person per SID mirrored from the PC (the SID is the opaque ref).
INSERT INTO chat_person(role, display_name, ref, created_at)
  SELECT 'child', MIN(name), sid, strftime('%s','now') FROM children GROUP BY sid;
UPDATE devices SET person_id = (SELECT p.id FROM chat_person p WHERE p.role='child' AND p.ref = devices.child_sid);

-- The family group (admin and every child) and one direct chat per child with the admin.
INSERT INTO chat_conv(kind, title, key, created_at)
  SELECT 'group', '', 'family', strftime('%s','now') WHERE EXISTS (SELECT 1 FROM chat_person);
INSERT INTO chat_member(conv_id, person_id)
  SELECT (SELECT id FROM chat_conv WHERE key='family'), p.id FROM chat_person p
  WHERE EXISTS (SELECT 1 FROM chat_conv WHERE key='family');
WITH adm(id) AS (SELECT id FROM chat_person WHERE role='admin' ORDER BY id LIMIT 1)
INSERT INTO chat_conv(kind, title, key, created_at)
  SELECT 'direct', '', 'direct:' || MIN(adm.id, c.id) || ':' || MAX(adm.id, c.id), strftime('%s','now')
  FROM adm, chat_person c WHERE c.role='child';
WITH adm(id) AS (SELECT id FROM chat_person WHERE role='admin' ORDER BY id LIMIT 1)
INSERT INTO chat_member(conv_id, person_id)
  SELECT v.id, x.id FROM adm
  JOIN chat_person c ON c.role='child'
  JOIN chat_conv v ON v.key = 'direct:' || MIN(adm.id, c.id) || ':' || MAX(adm.id, c.id)
  JOIN chat_person x ON x.id IN (adm.id, c.id);
