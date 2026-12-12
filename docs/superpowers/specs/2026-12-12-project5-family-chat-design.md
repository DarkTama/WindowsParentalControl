# Project 5: Family chat, mandatory phone link and PWA

Date: 2026-12-12 · Roadmap: [Parental Control v2](https://claude.ai/artifact/4L39i9hG1YP3ViMg36GVD9), project 5 of 5 · Builds on `main` (projects 1–4 merged)

## Intent

A web app (PWA) on the VPS that keeps working when the home PC is off. Parents and children talk in a family group chat and in a 1-on-1 chat per child, and the parental features (time left, asking for more, approving, locking) live inside those conversations as cards and quick actions. A child's phone must be linked, so the chat and the push notifications always have somewhere to arrive. On the PC the same pages open from the Agent, with the child's identity taken from the Windows session.

## Goals

1. **Chat on the VPS** (Go, same binary): group and 1-on-1 conversations, text, emoji, reply-to, read receipts, images, over a WebSocket with a polling catch-up. Hosted by the VPS itself, so it works when the PC is off.
2. **Web Push** to Android (and installed iOS 16.4+ PWAs) with VAPID keys the server generates and keeps.
3. **Images** compressed on the phone (WebP, longest side about 1600 px, 100–300 KB), stored on disk under `/data`, deleted with the chat after N months. The admin sees disk usage.
4. **Parental features in the chat**: the child sees time left and today's schedule ("per 14:05" when the PC is off), asks for extra time, a schedule change, a day off or a turn. The admin decides on request cards (Approve / Reject / Approve partially, quick reasons), uses quick actions per child (+15 / −15, lock, pop-up message) and sees who is on the PC.
5. **Mandatory phone link**, per child Required (default) / Remind / Off: 15 minutes a day without a linked phone, full-screen QR when they run out, one active phone per child, admin approval for a replacement, admin-made link for a child who is logged off, optional PIN for shared phones.
6. **PWA**: manifest, icons, install flows per platform, a service worker that never caches API or auth.
7. **PC Agent opens chat and requests** with a Windows-session identity (no picker, no acting as a sibling).
8. **Migration**: the "Saya:" picker goes, `/request` on the VPS becomes the chat, the LAN portal and Telegram keep working.
9. **A generic chat core**: persons with a role and sign-in methods, generic conversations, message kinds and hooks, in its own Go package that imports nothing parental. The parental behaviour is a second package on top. This keeps the road open to a family app for people who never touch the PC.
10. **Reliability on bad networks**: an offline outbox in the PWA (typed messages and asks wait on the phone and are sent on reconnect, never twice) and a VPS health monitor on the PC that tells the admin on Telegram when the VPS has been unreachable too long, once per outage.

## Non-goals

- **Voice calls** (WebRTC, signalling on the VPS, a TURN server). Sketched in "Later phase: voice calls"; the chat leaves room, nothing is built.
- **Retiring Telegram and the LAN `/request` portal.** Only the condition is written down ("after chat is stable"), with what must exist first (see Migration).
- End-to-end encryption (the admin must read everything, the PC and VPS both handle plaintext; decision 12 records the consequence).
- Message edit, reactions, typing indicators, stickers, GIFs, files other than images, link previews, search, message forwarding.
- Several admins or several families. One admin identity, one `pc_id` (the schema already carries it).
- A UI or a way to create a `member` (a relative who never uses the PC). The schema and the core support the role; see "Later: family members without a PC" and decision 45.
- Chat in a native app. PWA only.
- **A second chat server on the home network, and any automatic switch to it** ("LAN emergency mode"). Chat stays single-source on the VPS. A limited LAN page for requests and short messages is a later option, see "Later: LAN emergency mode".
- A new admin sign-in method. Admin on the VPS stays passkey only; TOTP stays on the home network.
- Releasing (still waits until all projects are done).

## Facts from the code that the design depends on

Everything below was read in the repository on 2026-12-12.

**VPS (`server/`)**
- One Go module, `modernc.org/sqlite`, `coder/websocket`, `go-webauthn`. Packages `app, auth, config, devices, ratelimit, store, tunnel, web`. `buildHandler` in `cmd/pcserver/serve.go` registers tunnel, then auth, then devices on one `http.ServeMux`; a new `chat` package (generic core) and a `family` package (parental adapter) register the same way.
- It runs as a Docker image built by `.github/workflows/server-image.yml` and started by Dokploy behind Traefik: `PCS_TLS_MODE=proxy`, listening `:8080`, `/data` volume, user `pcserver` (uid 10001), `PCS_TRUSTED_PROXIES` for client IPs. The workflow runs `go vet` and `go test -race` before the image.
- Migrations are numbered SQL files in `internal/store/migrations` (001–004 exist; 001 says "Chat tables (project 5) will use the `chat_` prefix"). Daily `VACUUM INTO` backups (`PCS_BACKUP_KEEP`) run in-process.
- `app.Deps` carries `Cfg, DB, Log, Tunnel (TunnelAPI), Limits, Now`. `TunnelAPI` has `Online, Forward, Call, Notify`. PC→VPS RPC ops are registered with `tunnel.RegisterOp`; VPS→PC with `Call/Notify`. Hooks (`tunnel.Identify`, `CheckOrigin`, `OfflineHook`, `OnHello`, `OnAck`) are package variables other packages set from their `Register`.
- Identity: `devices.Service.Compose(r)` turns the `__Host-pc_device` cookie into `{role:"child", childSid, deviceId}`; `auth.Identify` does the admin cookie. `/` is never forwarded: the VPS redirects admin → `/admin`, child → `/request`, others → `/v/unlinked.html`.
- `devices` already has: 6-digit link code next to the token, `status` `active|pending|revoked`, an approval RPC (`devices.approve`), `link_requires_approval`, a per-child cap (`Limits.DevicesPerChild` = 5), `hello` mirroring children into `children(pc_id, sid, name)`.
- The offline queue (`tunnel/queue.go`) accepts kinds `extension` and `schedule_change`, one open item per child per kind, 5 per child, 20 per PC, 24 h life, delivered in `seq` order on connect, acked `applied|dropped`.
- `SecurityHeaders` sets `Content-Security-Policy: default-src 'self'` on every response: no inline script, no `blob:` images, no worker rules beyond `'self'`. Chat needs `img-src 'self' blob: data:` and `connect-src 'self'`; the header becomes per-route (see Security).
- `web.Mount` serves `/v/{page}.html` and `/v/assets/*` from an embedded FS, `Cache-Control: public, max-age=3600` for assets, `no-store` for pages. No route exists outside `/v/` for `manifest.webmanifest` or `sw.js`.
- Static assets for the VPS pages are copies of the PC's `tokens.css` and `base.css`, kept equal by `scripts/sync-assets.ps1` and a Go test.

**PC (.NET)**
- `TunnelWorker` keeps the outbound WebSocket, answers `req` through `TunnelReplay` (loopback replay with `X-PC-Tunnel` secret and `X-PC-Identity`), answers `call`, applies `queue` items through `QueueApply` → `RequestSubmission.SubmitAsync` (same code as a live ask), and exposes `ITunnelRpc` (`Connected`, `CallAsync`). `TunnelGate` drops fake identity headers and refuses `/api/agent/*` for tunnelled requests.
- Requests and decisions: `POST /api/request` (`requestType` `extension` or `schedule_change`, `minutes`, `reason`, `targetDate`, `requestedStart/End`), `POST /api/admin/resolve-request {requestId, action approve|decline, minutes, reason}` through `RequestDecision.Apply` (first caller wins, so Telegram and web cannot both grant). A partial approval exists only for extensions (`minutes`); for `schedule_change` the requested minutes and times are applied as asked.
- Turns: `POST /api/turn`, `/api/turn/cancel`, `/api/turn/state`, `POST /api/admin/turn/resolve {requestId, action approve|decline|release, minutes, reason}`. `TurnWorker` escalates to the parent (`TurnEffectKind.Escalated`, reason `refused` or `no_answer`) and today that only sends a Telegram message.
- Admin actions the quick actions map to: `POST /api/admin/grant {userId, minutes}` (negative takes time), `POST /api/admin/lock-session`, `POST /api/admin/prompt/send`, `GET /api/admin/dashboard`.
- `LinkEndpoints` (`/api/agent/link/start|status`) resolves the caller by `TcpOwner.GetSessionAndSid` (client port → PID → Windows session → SID). This is the identity primitive the Agent will reuse for chat.
- Daily allowance comes from `ChildStatus.Total/Compute` and is read at 14 call sites (`UsageMonitorWorker`, `SessionTracker` ×4, `RequestState`, `WebServerHost` ×3, `BonusGrant`, `TurnRules`, `TurnService`). There is no single place to cap it.
- `UsageMonitorWorker` locks the session when the daily limit is reached. There is no "day off" concept: the only vehicles are a `schedule_change` request or a `ScheduleException`.
- Telegram is a long-polling bot inside the service (`TelegramBotService`): grace-request alerts with buttons, turn escalation, session notices, unauthorized-admin alerts, capture sending.
- Agent (`src/ParentalControl.Agent`): WPF + WinForms tray, no WebView2. It polls `http://127.0.0.1:<port>/api/agent/status?user=<name>` every 5 s. `ServiceUrl.OpenRequestPage()` opens `http://localhost:<port>/request?user=<username>` in the default browser. `LinkWindow` ("Hubungkan HP", QR, 2:00 countdown, shows 6-digit code) is shown from the tray and widget menus only when the tunnel is up.
- Web pages: `wwwroot/` embedded; `request.js` (585 lines, the "Saya:" picker), `request-mode.js` (`portalMode`), admin tabs with a free slot for a fifth tab, `components/` (`sheet`, `request-card`, `decline-sheet`, `message-sheet`).

## Architecture

```
 phone (PWA)  ──https/wss──▶  Traefik ──▶  pcserver (Go)  ◀──wss, outbound──  PC service (.NET)
 child's PC browser ─────────▶            │  chat_* tables, /data/chat/img        │  rules, requests, turns,
   (opened by the Agent)                  │  push (VAPID), retention, snapshots   │  usage, schedules (unchanged
 parent browser/PWA ─────────▶            │  devices, passkeys, queue (P4)        │  sources of truth)
                                          └── RPC both ways: cards, snapshots, decisions
```

**The chat lives on the VPS, not behind the tunnel.** Messages, images, read state and push subscriptions are VPS data. The tunnel stays a request/response pipe plus RPC; nothing streams through it. Consequences: chat works with the PC off, the PC cannot slow chat down, and the PC holds no chat history (a PC rebuild loses nothing).

**The PC stays the source of truth for rules.** Usage, schedules, requests, turns, the child list and every approval live on the PC. The VPS keeps a **mirror for display** (snapshots, cards) and queues what a child asks while the PC is off. When the two disagree, the PC wins and pushes a correction.

| Data | Owner | Copy on the other side |
|---|---|---|
| Messages, images, read marks, push subscriptions, PIN hash, retention setting | VPS | none (the PC fetches only an unread count) |
| Devices, passkeys, admin sessions, link tokens | VPS (P4) | PC asks by RPC (`devices.list`) and keeps the last known link state per child |
| Usage, limits, schedules, grace requests, turns, link mode per child, children list | PC | VPS `fam_snapshot` and `fam_card` (display only, labelled "per HH:mm") |
| A child's ask made while the PC is off | VPS queue (P4) until acked, then PC | card state `queued` → `pending` |
| Approval decisions | PC (`RequestDecision`, `TurnService.Decide`) | card state follows the PC's answer |
| Link approvals (second phone) | VPS | PC is told by `device.linked/revoked` |

### Generic chat core and the parental layer

The owner plans to grow this into a family app for people who never touch the PC (relatives in the group, messaging whoever is on the PC). So the chat is built as a **generic core** with the parental behaviour on top. This is a rule of the code layout, enforced by a test, not only a preference.

| Package | Knows about | Never imports |
|---|---|---|
| `server/internal/chat` (core): persons, conversations, members, messages, media, push, retention, WebSocket hub, storage stats | `store`, `ratelimit`, `push`, its own embedded UI | `auth`, `devices`, `tunnel`, `app`, `family`, anything with "child", "SID", "PC", "request" in its API |
| `server/internal/push` | `store` | everything else |
| `server/internal/family` (parental adapter) | `chat`, `auth`, `devices`, `tunnel`, `app` | nothing imports it except `cmd/pcserver` |

A Go test (`TestChatCoreHasNoParentalImports`) reads the import lists of `internal/chat` and `internal/push` and fails if they name a forbidden package. A second test greps the core for the words `sid`, `child`, `grace`, `turn`, `queue` outside test files and comments.

**What the core exposes** (the seams the parental layer plugs into):

- `chat.Principal{PersonID int64, Role string, Method string, CredentialID string}`: who is calling. `Role` is `admin | child | member`; `Method` is `passkey | device | pc_session`. The core never reads cookies: `chat.Env.Authenticate func(*http.Request) (Principal, bool)` is set by `cmd/pcserver` (the `family` adapter builds it from `auth.Identify` and `devices.Compose`).
- `chat.Policy` (interface with defaults): `CanRead(p, conv)`, `CanPost(p, conv)`, `CanDelete(p, msg)`, `OnConversationCreated(conv)`, `QuietHours(person)`. The default policy is "members of a conversation read and post; the sender deletes within 15 minutes". The family policy adds: the admin is an **observer** member of every conversation (the "admin reads everything" rule), the admin may delete anything, children's quiet hours.
- **Message kinds** are a registry: `text` and `image` are built in; the family layer registers `card` and `system` (`chat.RegisterKind(kind, validate, render-for-push)`). A message has a generic `payload` JSON; the core stores and forwards it and calls the kind's push renderer, and knows nothing of what a card means.
- **Hooks**: `OnMessage(msg)` (family: nothing yet, voice later), `OnPurge(msgIDs)` (family: delete its own card rows), `OnRead(person, conv, upTo)`.
- **Persons are generic** (next section): the family adapter creates a `child` person for each child it mirrors from `hello`, keyed by the opaque `ref` (the SID), and the admin person at first passkey enrolment. The core stores `ref` and never interprets it.

**Members and roles.** A person has a role and one or more sign-in methods, and neither is tied to a Windows SID:

| Role | Project 5 | Later |
|---|---|---|
| `admin` | exactly one person, signs in by passkey | more than one admin possible (schema allows it) |
| `child` | one per child on the PC, signs in by linked device or PC session | unchanged |
| `member` | **schema and server support, no UI, no way to create one** (decision 45) | invited relatives, no PC involvement |

Sign-in methods hang off the person: passkeys (today only the admin's), devices (`kind` `phone` or `pc`), and later invites. Existing tables `passkeys` and `devices` get a nullable `person_id` (backfilled by the migration for the admin and for each existing device's child); `Authenticate` returns the person, so no chat code ever looks at `child_sid`.

### Real-time transport: WebSocket

| | Polling | SSE (+POST to send) | **WebSocket** |
|---|---|---|---|
| Traefik / Dokploy | trivial | needs no buffering, idle timeout care | upgrades pass with no config; the tunnel already proves it on this stack |
| Client→server | POST | POST | same socket (send, read marks, focus) |
| Server RAM | none held | one goroutine and response per client | one goroutine pair and a 64 KiB buffer per client |
| iOS PWA in background | works on resume | killed, reconnect | killed, reconnect; push covers the gap |
| Voice call signalling later | no | one-way only | **same socket, new frame types** |
| Cost of ours | latency 5–15 s, battery | a second code path to send | one framing we already know from the tunnel |

Chosen: **one WebSocket per open app** at `/ws/chat`, plus a plain REST read path (`GET /api/chat/msgs?after=<id>`) that is used on every (re)connect, every time the app returns to the foreground and as the fallback when WebSocket is blocked (poll every 10 s while visible). Writes always have a REST equivalent (`POST /api/chat/msgs`) so a client behind a proxy that kills WebSocket still works. Traefik idle timeout is longer than our 25 s ping. Expect 3–6 sockets at once for one family; the server caps at 50.

**WebSocket frames** (JSON text, one per message, ≤ 64 KiB, field `t` is the type; `v:1` is sent once in `ready`):

| Direction | `t` | Fields |
|---|---|---|
| S→C | `ready` | `v`, `me {personId, role, name, method}`, `convs [{id, kind, title, unread, lastMsgId}]`, `serverTime`, `pcOnline` |
| C→S | `send` | `conv`, `clientId`, `kind text\|image`, `body?`, `imageId?`, `replyTo?` |
| S→C | `ack` | `clientId`, `id`, `createdAt` (or `err` with `code`) |
| S→C | `msg` | `conv`, `m {id, sender, kind, body, replyTo, image, card, createdAt, deletedAt}`; sent for new messages and for tombstones |
| C→S | `read` | `conv`, `upTo` |
| S→C | `read` | `conv`, `by`, `upTo` |
| S→C | `card` | `conv`, `msgId`, `card {kind, state, payload}` (state change of a request card) |
| S→C | `snapshot` | `children [...]`, `asOf`, `pcOnline` |
| C→S | `focus` | `visible bool` (decides whether push is sent) |
| both | `ping` / `pong` | every 25 s from the server; 60 s without a frame closes the socket |
| reserved | `call.*` | voice phase; unknown `t` is ignored by both sides |

### Message storage

New migration `005_chat.sql`. Tables prefixed `chat_` belong to the generic core; tables prefixed `fam_` belong to the parental layer. Times are unix seconds like the rest.

```sql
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
  attached_at INTEGER                 -- NULL until a message uses it; orphans are removed after 1 h
);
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
```

Rules:
- **Conversations.** `family` (one group) and one `direct` per child with the admin are created by the family adapter when a child first appears in `hello` (the VPS already mirrors the list); the core does not know why. Membership is stored, not implied: every read and every write checks `chat_member` (and `Policy`) for the caller's **person**, never an id the client sends (test in Task 4 of the plan). The admin is a participant of the group and of each child's direct chat; the "admin reads everything" rule is the family policy adding the admin as an **observer** to any other conversation that is ever created, so a future child-to-child direct chat is readable by the parents without touching the schema.
- **Sender** is always derived from the authenticated person, never from the body.
- **Idempotency.** `UNIQUE (sender_id, client_id)`: a retried `send` returns the first row's id.
- **Ordering and cursors.** `id` is the order. A client keeps `lastMsgId` per conversation and fetches `after=`; history paging uses `before=` with `limit` ≤ 50.
- **Read receipts.** `chat_member.last_read_id` moves forward only; observers do not produce receipts. Direct: "Dibaca" when the other participant's mark ≥ the message id. Group: "Dibaca n/m" from the participants' marks.
- **Deleting.** A tombstone keeps the row (replies and ordering stay valid), blanks `body` and `payload`, removes the image file and sets `deleted_at/by`. Who may delete is `Policy.CanDelete` (decision 11).
- Text is stored and delivered as plain text. The client renders it with `textContent`; there is no markup and no auto-linking in v1.

### Image storage

- **On the phone.** The page decodes the picked image (`createImageBitmap` with `imageOrientation:'from-image'`, which also applies EXIF rotation), draws it on a canvas at a longest side of 1600 px, and encodes with `canvas.toBlob(..., 'image/webp', q)`, q starting at 0.78 and stepping down until the blob is ≤ 300 KB (floor 0.5). Browsers that cannot encode WebP (Safari returns PNG for an unknown type) are detected by `blob.type`, and the page encodes JPEG instead. A 320 px thumbnail is produced the same way (about 10–25 KB). Re-encoding through a canvas drops EXIF, so no GPS leaves the phone. The sizing and quality loop is a pure module with a node test.
- **Upload.** `POST /api/chat/images` (multipart: `file`, `thumb`; `conv`). The server reads at most 1.5 MiB + 150 KB, streams to a temp file, then:
  - checks the magic bytes (`RIFF....WEBP` or JPEG `FFD8FF`), rejects everything else including SVG, GIF, HEIC, PNG;
  - reads dimensions with `golang.org/x/image/webp.DecodeConfig` / `image/jpeg.DecodeConfig` (header only, no pixel decode, tiny RAM); rejects a longest side over 2048 px or a thumbnail over 640 px;
  - removes metadata the client should have dropped anyway: JPEG APP1/APP2/COM segments, WebP `EXIF` and `XMP ` chunks (a small chunk walker, tested with fixtures);
  - writes `/data/chat/img/<aa>/<bb>/<id>.<webp|jpg>` and `<id>.t.<ext>` (`aa`, `bb` are the first two bytes of the id; mode 0600, directories 0700), records the row, returns `{imageId, w, h}`.
  The image is attached by a following `send` with `imageId`. An image not attached within 1 hour is deleted by the retention job.
- **Serving.** `GET /api/chat/img/<id>[?t=1]` checks the session, then the caller's membership of the conversation the image belongs to; answers with a fixed `Content-Type` from the row, `X-Content-Type-Options: nosniff`, `Cache-Control: private, max-age=31536000, immutable`, `Content-Disposition: inline`. The id is 128 random bits, so the URL is not guessable, and it still needs a session.
- **Limits.** Per child 30 images a day, 6 an hour; the admin 100 a day. Uploads are refused with `storage_low` when the data volume has less than 10% free. At most 4 uploads run at once (RAM).
- Images never go through the tunnel.
- **Budget on this VPS** (40 GB): 200 KB × 30 images a day is 6 MB a day, about 540 MB for 3 months in the worst realistic case; the default retention keeps it far from the limit. Backups copy the database only; the image folder is not part of `VACUUM INTO` and is not backed up (documented; photos are expendable by design).

### Retention job

- One goroutine in the server process, daily at `PCS_RETENTION_TIME` (default `03:40` in `PCS_TZ`, after the 03:10 backup).
- Setting `retention_months` in `server_kv` (admin Settings; allowed 1, 2, 3, 6, 12; default 3; there is no "never", the disk is small). A cutoff of "now minus N calendar months".
- Steps, in batches of 500 so the writer is never held long: select messages older than the cutoff → delete their image files (thumb first) → delete `chat_msg` rows → delete `chat_image` rows with no message; call the `OnPurge(msgIDs)` hook (the family layer deletes the `fam_card` rows of those messages once their state is final); delete orphan images older than 1 hour; delete `chat_push` rows with `failures ≥ 5`; run `PRAGMA wal_checkpoint(TRUNCATE)` and `PRAGMA incremental_vacuum`. Idempotent and safe to re-run after a crash. Unreferenced files found on disk (a crash between file write and row insert) are removed by a sweep of the directory against `chat_image`.
- The Settings screen shows, before the admin saves a shorter period, "ini akan menghapus X pesan dan Y foto sekarang" (a `COUNT`, no deletion).
- An audit row records each run (counts, bytes freed). Message bodies are never logged.

### Disk usage for the admin

`GET /api/chat/admin/storage` returns `{diskTotal, diskFree, chatImageBytes, dbBytes, imageCount, messageCount, oldest, nextRunAt}`. The disk numbers come from `syscall.Statfs` on `PCS_DATA_DIR` behind a small interface (a stub on Windows so tests build; the server only runs on Linux). Settings shows a bar and turns amber under 20% free, red under 10% (uploads then stop, see above). `chatImageBytes` is the `SUM(bytes + thumb_bytes)` of `chat_image`, so the endpoint costs one query, not a directory walk.

### Web Push

- **Library and keys.** `github.com/SherClockHolmes/webpush-go` (pure Go, `aes128gcm`, VAPID) or, if it does not resolve or fit, RFC 8291/8292 by hand with the standard library plus `golang.org/x/crypto/hkdf` (about 200 lines). The first task checks that the module resolves, like project 4 did. On first start the server generates an ECDSA P-256 VAPID key pair and stores it in `server_kv` (`vapid_private`, `vapid_public`), **in the database, not a file**: the daily backup then restores the same keys, and a restore does not silently invalidate every subscription. The public key is served at `GET /api/chat/push/key`. `PCS_VAPID_SUBJECT` (default `PCS_ORIGIN`) fills the JWT `sub`. Keys are never rotated automatically; `pcserver push rotate-keys` exists and tells every client to resubscribe on its next open.
- **Subscribing.** The page calls `Notification.requestPermission()` from a button, then `registration.pushManager.subscribe({userVisibleOnly:true, applicationServerKey})`, then `POST /api/chat/push/subscribe {endpoint, keys, hidePreview}`. The subscription is bound to the authenticated person and to the credential that made it (admin session, device or PC session); revoking the credential deletes it. Endpoints must be `https` and on an allow-list of push services (`fcm.googleapis.com`, `updates.push.services.mozilla.com`, `*.push.apple.com`, `*.notify.windows.com`), which stops the server being used to call arbitrary URLs (SSRF). A test double replaces the allow-list in tests only.
- **When a push is sent.** For each new message, for every member except the sender: skip if that member has a live socket whose last `focus` said `visible:true`; skip during that member's quiet hours (children only by default; cards and "pesan penting" from the admin ignore them); otherwise send. Pushes to the same conversation within 10 s are coalesced into one ("3 pesan baru") using `tag = conv-<id>` and `renotify`. A request card pushes to the admin immediately and never coalesces. TTL 24 h, `Urgency: normal` (reserved `high` for calls).
- **Payload.** At most 1 KB: `{title, body, tag, url, convId, msgId}`. Title is the sender's name; body is the first 80 characters, or "Pesan baru" / "Foto" when the device chose to hide previews or the message is an image. The service worker shows it and opens `url`.
- **Failures.** `404/410` removes the subscription at once; other errors increment `failures` and the row is dropped at 5 in a row. Sending uses a pool of 4 workers and a bounded in-memory queue of 500; overflow is logged and dropped (the message is still delivered in-app).
- **Badge.** The service worker calls `navigator.setAppBadge(unread)` where it exists (Android Chrome, installed iOS).

| | Android (Chrome, Samsung Internet) | iPhone / iPad (iOS 16.4+) |
|---|---|---|
| Push | Yes, in a browser tab or installed; delivered through FCM, so it needs Google Play Services and the app not force-stopped | **Only** after "Add to Home Screen", permission asked from a tap inside the installed app; no push in a normal Safari tab |
| Install prompt | `beforeinstallprompt` can be captured | None: only the Share → Add to Home Screen steps |
| Cookies of installed app | Shared with Chrome (a WebAPK uses the same profile) | **Separate jar**: link from inside the installed app |
| Silent push | Allowed | Not allowed: every push must show a notification or the subscription is revoked |
| Badge API | Yes | Yes when installed |
| Background socket | Killed, push covers | Killed, push covers |
| Our promise | Supported and tested | Same code path, **best effort**: tested only if an iPhone is at hand (decision 17) |

### PWA

- **Files.** `/manifest.webmanifest` (`name`, `short_name`, `start_url:"/"`, `scope:"/"`, `display:"standalone"`, `theme_color`/`background_color` from the Ink & Gold tokens, `lang`, icons 192 and 512 `any` plus a 512 `maskable`, all PNG generated once from `icon.ico`/the brand mark and committed), `/sw.js` served from the origin root with `Cache-Control: no-cache` and `Service-Worker-Allowed: /`, and the app under `/chat`. These are new routes outside `/v/`.
- **Service worker rules** (the contract, with a node test that drives the handler with a fake `fetch` and `caches`): precache only the versioned shell under `/v/assets/chat/` (JS, CSS, tokens, i18n, icons, the offline fallback page); `fetch` handler answers **only** requests for those exact precached URLs from cache; **everything else is network-only and never stored**: `/api/*`, `/auth/*`, `/ws/*`, `/admin`, `/v/*.html` pages, images from `/api/chat/img/*`, all non-GET requests, and any request carrying `Authorization`. A navigation that fails shows the offline fallback page ("Tidak ada koneksi"). The cache name carries the build version; `activate` deletes older caches; a new worker shows an "Perbarui" toast and `skipWaiting` only when the user taps it (no surprise reload while typing). Also handles `push` and `notificationclick` (focus an open window or open `url`).
- **Install, per platform** (it can never be forced):
  - **Android Chromium:** capture `beforeinstallprompt`, keep the event, and show a "Pasang aplikasi" button right after a successful link and in the chat header; one tap calls `prompt()`. `appinstalled` hides it and stores a flag.
  - **iPhone:** no prompt exists. On an unlinked iOS Safari tab the page shows, **before** the link step, the three steps with the Share icon (Share → Add to Home Screen → Add) and an "Saya sudah memasang" button that only explains "buka aplikasinya dari layar utama". The link itself (QR scanner or 6-digit code, both already built in project 4) happens **inside the installed app**, because its cookie jar is not Safari's. Detection: `navigator.standalone === true`.
  - **Normal browser tab on any platform:** while `display-mode: standalone` is false, a slim "Pasang aplikasi" banner stays (dismissible for the session only, never permanently).
- **Routing.** `start_url:"/"` works because `/` is routed by visitor. After project 5: admin → `/chat`, linked child → `/chat`, others → `/v/unlinked.html`. The existing admin dashboard stays at `/admin` (served by the PC through the tunnel), linked from the chat header ("Kendali") and the fifth slot of its bottom nav.
- Strings: every new string is a key in the `i18n` pair of the VPS pages (`id`, `en`), parity-checked. Ink & Gold tokens, no gradients, no emoji in UI chrome, controls ≥ 40 px (primary 44 px), no `innerHTML`, no `alert/confirm`. Emoji inside user text are fine and rendered as text.

### Offline outbox in the PWA

Messages and asks typed while the phone has no connection are not lost and not duplicated.

- **Where.** IndexedDB database `pcchat-outbox` in the page (not the service worker, so it also works on iOS where Background Sync does not exist). One store `items` keyed by the client-generated id (`clientId`, 128-bit random, made when the user taps send), with `{clientId, kind: 'msg'|'ask', conv?, body?, replyTo?, imageBlob?, thumbBlob?, ask?, createdAt, state: 'pending'|'sending'|'failed', tries, lastError}`.
- **What the user sees.** The message appears at once in the thread in its place with a small **clock icon** (pending); a tick when the server acknowledges it; "Gagal terkirim" with Coba lagi and Hapus after a permanent error (for example `request.pending`, a refused ask, a revoked device). An ask typed offline shows in the child's thread as a pending card ("Menunggu jaringan") that becomes the `pending`/`queued` card on delivery, so the child sees one object, not two.
- **When it sends.** In order per conversation, one item at a time: on socket `ready`, on the browser `online` event, on `visibilitychange` to visible, and every 30 s while visible with items waiting. Order of items in one conversation is kept; a failure that is not network-related stops that conversation's line only for that item (marks it `failed`) and goes on with the next.
- **No duplicates.** The server de-duplicates by the same id: `chat_msg UNIQUE (sender_id, client_id)` for messages (already in the schema) and `fam_ask_dedupe (person_id, client_id)` for asks. A retry after a lost acknowledgement gets the first answer back, never a second row. Images upload first (`POST /api/chat/images` is itself idempotent on a `clientId` field, returning the same `imageId`), then the message is sent with it.
- **Limits.** At most 50 items and 10 images (≤ 300 KB each, so about 3 MB of IndexedDB) per device. A pending ask older than 24 hours is dropped on the phone with a notice (the same life as the P4 queue; the server enforces the midnight rule for extension asks anyway). A message older than 7 days is offered as "Kirim ulang?" instead of sending by itself.
- **Privacy.** The outbox holds unsent text and photos, so it is cleared on logout, on a 401 that means "device revoked", and when the PIN lock engages. It is per origin and per profile. It is never copied into the service worker's caches.
- **Not promised.** A message is not sent while the app is closed (no Background Sync on iOS, and the Android one is only an enhancement we do not rely on); it goes out the next time the app opens.

### Chat inside the parental flows

**Cards.** A request card is a `chat_msg` of kind `card` pointing at a `fam_card`. It lives in the DM of the child concerned (the admin and that child see it) and pushes to the admin. Card states and who moves them:

| Card | Created by | Admin buttons call | State comes from |
|---|---|---|---|
| `extra_time`, `schedule`, `day_off` | the PC (`fam.card.upsert` after `RequestSubmission` succeeds), or the VPS as `queued` when the child asks with the PC off | `POST /api/fam/card/{id}/decide` → VPS forwards `POST /api/admin/resolve-request` through the tunnel | the PC's `RequestDecision` result, returned in the response and pushed again by `fam.card.upsert` |
| `turn` | the PC's `TurnWorker` on `Escalated` (refusal or no answer within the existing 5-minute window) | → `POST /api/admin/turn/resolve` | `TurnService.Decide` |
| `link` (second phone) | the VPS when a redeem finds an active phone | VPS-local: approve activates the new device and revokes the old one in one transaction | VPS |

- **Idempotent upsert.** `fam.card.upsert {refKind, refId, childSid, kind, state, payload, queueSeq?}` finds the card by `(ref_kind, ref_id)` (or by `queue_seq` for the first upsert of a queued ask), never moves a final state back to `pending`, and broadcasts a `card` frame. If the admin decides in Telegram or the web dashboard instead, the PC's own `resolve` path calls the same upsert, so the chat follows. Whoever decides first wins, exactly as `RequestDecision.Apply` already guarantees; the second tap gets `AlreadyResolved` and the card shows the true state.
- **Approve / Reject / Approve partially.** Extra time: partial = `minutes` below the asked value (already supported). Schedule and day-off: partial means the admin edits minutes and window before approving; `resolve-request` gains optional `minutes`, `start`, `end` for `schedule_change` (small PC change, decision 30). Reject carries a quick reason from the existing decline presets (`decline-sheet.js`) or free text (≤ 200 chars).
- **Child asks.** From the chat, "Minta tambahan waktu", "Ubah jadwal", "Minta libur", "Minta giliran" open small sheets. `POST /api/fam/ask {clientId, kind, ...}` on the VPS (`clientId` makes a retry from the phone's outbox return the first answer through `fam_ask_dedupe`, so an ask is never created twice): with the PC on it forwards `POST /api/request` (or `/api/turn`) as the child, so all PC validation (daily limit, pending rule, disabled) applies and its error codes are shown; with the PC off it uses the P4 offline queue (`extension`, `schedule_change`; a day-off ask is a `schedule_change`) and creates a `queued` card the child can see ("Dikirim saat PC menyala"). Turn requests stay refused while the PC is off (nobody can be at it).
- **Day off.** The PC has no such concept. "Minta libur" is a `schedule_change` for a chosen date using an admin-set template (default 480 minutes, 07:00–22:00), shown to the admin as a day-off card (decision 29).
- **Quick actions** (admin, per child, only while the PC is on; buttons disabled with "PC mati" otherwise): +15 and −15 → `POST /api/admin/grant {userId, minutes}`; Lock → `POST /api/admin/lock-session`; Pop-up message → `POST /api/admin/prompt/send`. They go through the existing allow-listed admin routes with the admin identity; the VPS adds one chat system line ("+15 menit untuk Kakak") to the DM so both sides see what happened.
- **Time and schedule view (child) and "who is on the PC" (admin).** The PC pushes `fam.snapshot` over RPC: per child `{sid, name, remainingMin, usedMin, totalMin, today {minutes, start, end, isException}, week [...], active, locked, linkMode, capped}` and `asOf`. Sent on connect, on any change (sign-in/out, lock, grant, request decision) and every 60 s while a child is signed in. The VPS stores the latest row in `pc_snapshot` and broadcasts a `snapshot` frame. The page shows the child's own numbers and counts the remaining time down locally only while `pcOnline` and `asOf` is under 2 minutes old; otherwise it prints "per HH:mm". Admin sees all children, with the active child highlighted.
- **Unread to the PC.** The VPS calls `fam.unread {childSid, count}` on the PC when a child's unread count changes; the service keeps it for the Agent's badge.

### PC Agent: opening chat with a Windows-session identity

Options considered:

| Option | Identity | History in sync | Cost and risk |
|---|---|---|---|
| **A. Agent asks the service for a short-lived sign-in token; opens the VPS chat in the child's browser** (chosen) | SID from `TcpOwner` on the Agent's loopback call; the service asks the VPS to mint the token; the VPS knows the SID | Same VPS pages and data as the phone | No new dependency. The page is the real PWA page. Needs internet on the PC (chat is on the VPS anyway) |
| B. WebView2 inside the Agent | SID from the Agent process | Same pages | New runtime dependency and installer step, 80–150 MB RAM per child session, page still needs a credential to reach the VPS, so it needs A's token anyway |
| C. Browser to the LAN service (`127.0.0.1:5050/chat`), the service proxies to the VPS | SID from `TcpOwner` on every request | Same data | The tunnel is request/response only: WebSocket and image upload would need a second streaming path through the service; service becomes a chat proxy with the PC secret, a large new attack surface; the page's origin is plain HTTP, so no service worker or push on the PC |

**Chosen: A.** Flow:

1. The child clicks "Obrolan" or "Permintaan" in the Agent (tray, widget). The Agent calls `POST http://127.0.0.1:<port>/api/agent/chat/open {to: "chat"|"ask"}`.
2. The service resolves the caller with the same `ResolveCallerSid` used by `link/start` (TCP owner → PID → session → SID). Administrators and unknown accounts are refused (`chat.not_allowed`): the admin on the PC signs in with a passkey (Windows Hello works), like anywhere else. The service refuses when the tunnel is down (`vps.offline`).
3. The service sends RPC `fam.session.create {childSid, childName}` over the tunnel (authenticated by `pc_secret`). The VPS creates a one-time token (20 random bytes, hashed, **60 seconds**, single use) and returns `https://<domain>/pc#<token>`.
4. The Agent opens that URL in the child's own session: Microsoft Edge in app mode (`msedge --app=<url>`, no tabs or address bar) when Edge is installed, else the default browser (decision 23). The token is in the URL **fragment**, never in a log or Referer.
5. `/pc` is a VPS page that posts the token to `POST /api/vps/pcsession/redeem`; the VPS atomically consumes it, creates a device row of **kind `pc`** (`expires_at` = now + 12 h, name "PC · <Windows user>"), sets `__Host-pc_device`, and redirects to `/chat` (or `/chat#/ask`). The PC session cookie lives in that child's browser profile only.
6. From then on the page is identical to the phone's and talks to the VPS directly, so history is in sync and there is no streaming through the service.

Security notes: the identity primitive is the Windows session that owns the loopback TCP connection, so a sibling signed in on the same PC (another Windows session) gets their own SID, never a name from a request; the service never accepts a SID or username from the Agent's body. The token travels service→VPS over TLS, VPS→service→Agent over loopback, and dies in 60 s. A `pc` device does not count toward the one-phone rule, does not satisfy the "phone linked" check, appears in the admin device list as a PC session, and is revoked by the same "Cabut". A child who copies the cookie out of their browser can act as themselves for at most 12 hours from another machine, which is already the full extent of what they can do on their own PC. If the VPS is unreachable, the Agent shows "Obrolan butuh internet" and opens nothing.

### Mandatory phone link

**Per-child mode** (PC setting `link_mode_<sid>` ∈ `required|remind|off`, default `required`; admin Settings → child; also the cap length `link_free_minutes` default 15 and `link_cover_idle_minutes` default 3).

| Mode | Unlinked child |
|---|---|
| Required | Only `link_free_minutes` (15) of the child's own daily quota. The link window opens by itself after sign-in (no "Nanti"). When the 15 minutes are used, a full-screen QR window covers the screen. A link opens the rest of that day's quota at once |
| Remind | Full quota. The link window opens after sign-in with "Nanti"; "Nanti" hides it until the next day |
| Off | Nothing happens (a child without a phone) |

**Where it is enforced: the PC, in one place.** A new `LinkGate` (Core) answers `Gate(sid, now)` with `None | Capped(freeMinutes) | Cover`. It applies only when all hold: mode is `required`, the PC is paired (`vps_enabled`), the **tunnel is connected right now**, and the child has no active phone in the last known link state. That implements "the limit does not apply when the PC is not paired or the VPS cannot be reached". A new `ChildAllowance` replaces `ChildStatus.Total` for child-facing and enforcement code: `Total = min(normalTotal, cap)` when capped, and carries `Capped = true`. Admin dashboards keep the real number and show a "Dibatasi: HP belum terhubung" badge. The 14 call sites are listed and classified in the plan.

**Link state on the PC.** Table `child_link_state(sid, linked, since, checked_at)` (additive). It is rewritten from the VPS on every tunnel connect (the existing RPC `devices.list` filtered to `kind='phone', status='active'`) and by the existing `device.linked` / `device.revoked` calls while connected. A service restart reads the table first, so nothing flashes before the tunnel is up. A phone revoked on the VPS while the PC was off is found at the next connect.

**Time rules.** Usage accrues as today; in Required mode, `UsageMonitorWorker` stops charging time while the child's link screen is the foreground window (the Agent sends `POST /api/agent/link/screen {open:true}` every 15 s while it is; the service believes it for 20 s). "Capped" reaching zero is **not** the normal "limit reached" lock: it turns the gate to `Cover`, which tells the Agent to show a full-screen, topmost QR window (code and QR, countdown, a "Keluar" sign-out button). If the cover shows and the child leaves it without input for `link_cover_idle_minutes` (the Agent already tracks input idle), the service logs the child off with a notice. If the Agent stops reporting while in `Cover` for 60 s (process killed), the service locks the session itself. When the phone links, `device.linked` flips the state, the gate becomes `None`, the Agent closes the cover and the rest of the day's quota is simply the normal allowance (the 15 minutes already used are inside it). The schedule window and the real daily limit still apply on top.

**One active phone per child.** The VPS's per-child cap becomes 1 for `kind='phone'`. A redeem when an active phone exists creates the new device as `pending` (the P4 pending machinery) and creates a `link` card for the admin. **Approve** activates the new device and revokes the old one in a single transaction, sends `device.linked` and `device.revoked` to the PC, and posts a system line; **Reject** revokes the pending device. A pending device cannot use chat or the portal; it sees "Menunggu persetujuan orang tua". A pending link expires after 7 days. The first phone of a child still links without approval (unless `link_requires_approval` is on).

**Admin-created link.** The admin page (VPS-native, so it works with the PC off and for a child who is logged off) calls `POST /api/vps/link/admin-create {childSid}` (admin session + CSRF Origin). It reuses the `link.create` logic (token + 6-digit code) with a **10-minute** life and shows the QR and the code on the admin's screen for the child to scan or type; it counts in the 5-per-hour limit. The code is never put in the chat.

**Optional per-child PIN** (shared phones). Set or cleared by the admin per child (4–6 digits, minimum 4). Stored as `argon2id` (via `golang.org/x/crypto/argon2`) with a per-row salt in `chat_person_pref`. When set, a child device (phone or PC session) must `POST /api/chat/pin/unlock {pin}` before any child route answers; the unlock is a second cookie `__Host-pc_unlock` valid until 30 minutes idle or until the app is closed for 5 minutes. 5 wrong tries lock that child for 15 minutes (global per child, not per device, so a second phone does not reset the count); the admin can clear the lock. PINs are never logged. The PIN protects against a sibling picking up the phone; it does not defend against someone who has the phone and the cookie for longer than that (decision 37).

### Watching the VPS from the PC

The VPS is now the family's front door and its chat. A crashed container is restarted by Dokploy and the image has a `HEALTHCHECK` on `/healthz`, but a VPS that is down, out of disk or unreachable would otherwise be noticed only when someone complains. The PC is the one machine that already has a Telegram bot and a tunnel to the VPS, so it watches.

- **A new hosted service `VpsHealthMonitor`** in the service, idle unless `vps_enabled`. Every 60 s it records the tunnel state (`TunnelWorker.Connected`) and does `GET <vps_url>/healthz?deep=1` (5 s timeout; `deep=1` makes the server also run `SELECT 1` on the database and check that the data volume is writable, so a hung database or full disk is "unhealthy", not "ok"). The VPS counts as **reachable** when the tunnel is connected or the health call returns 200.
- **Outage and alert.** The first failing minute starts an outage (`vps_outage_since`, stored, so a PC restart does not reset it). When the outage is older than `vps_alert_minutes` (default **5**, `0` turns it off) the monitor sends **one** Telegram message to the admin ("VPS tidak terjangkau sejak 14:05 …") and logs `VPS_OUTAGE_ALERTED`. It does not repeat while the outage lasts. When the VPS is reachable again it sends **one** recovery message with the outage length and logs `VPS_RECOVERED`; if it recovers before the threshold, nothing is sent at all.
- **Not blamed on the VPS:** when the PC itself has no internet (`TelegramBotService.CheckConnectivityAsync` false) the outage is paused, not counted, and no alert is possible anyway; a Telegram alert that cannot be sent is kept in the existing `pending_telegram_queue` and goes out when the connection is back (with the real outage times in it).
- The message language follows `language_preset` (Telegram text elsewhere is single-language too, a known limit). The Beranda strip "VPS tidak terjangkau" shows while an outage is open.
- Boundary: this watches only the VPS. It does not restart anything and it does not replace Dokploy's own restart policy and the container healthcheck; it is the human-facing alarm.

### Migration: `/request`, the picker, Telegram

| Piece | During project 5 | After "chat is stable" |
|---|---|---|
| **"Saya:" picker** | Removed. `request.js` loses the chip row and `?user=`; `PortalUser.Resolve` and `RequestState.ResolveRequestUser` lose the console-user and `?user=` guesses. Identity: tunnel identity (phone), else **TCP owner SID** for a loopback caller (the PC), else none. A LAN phone with no identity gets a page that says how to link (or "buka dari PC") and no names. `ServiceUrl.OpenRequestPage` stops sending `?user=`. The admin's `?user=` testing mode in a signed-in admin session stays | gone |
| **`/request` on the VPS** | When chat is on for the family (flag `chat_enabled`, set by the admin once after deploy; default off until the first full-chat check), `/request`, `/api/request*` UI redirects to `/chat`; the API routes keep working because the chat and the queue use them | redirect only |
| **`/request` on the LAN / PC** | Stays as the fallback (also when the VPS is down), no automatic switch, with identity from the Windows session. The Agent's "Permintaan" now opens the chat's ask sheet when the PC is paired and online, else the LAN page | removed, see conditions |
| **Telegram** | Unchanged and a **fallback** until chat is proven stable: it keeps working when the VPS or the chat is down, which is also why the VPS monitor alerts through it. Every alert still goes out; the chat adds a second path. A decision made in either place updates the other (the PC's resolve path upserts the card). Nothing is mirrored into Telegram from chat | switch off per category, code kept behind `telegram_enabled` |

A consequence to know: without a VPS, a phone on the home network can no longer ask for time (no picker, nothing to identify it). The PC itself still can. This follows the decision to drop the picker; the owner's flow assumes a VPS (decision 39).

**Conditions to retire Telegram and the LAN portal** (not part of this project; written so the next one is not guessed):
1. At least 30 days where every parent decision was taken in the chat with Telegram alerts switched off for one test week and no missed request.
2. The chat covers what Telegram still does alone: security alerts (unauthorized admin sign-in, new admin session through the tunnel, new phone linked), "PC went offline/online" (the VPS knows presence; add a push), child sign-in/out notices (system lines or push), screen capture delivery (to the admin only, with its own retention), and "pop-up reply from the child".
3. Push reliability measured: delivered-to-opened ratio on the admin's phone over those 30 days with no silent failure (the `chat_push` failure counters and an admin-visible "notifikasi tidak aktif" warning exist).
4. A way to reach the parent when push is dead (the admin screen warns after 3 undelivered cards; a fallback channel is decided then).
5. A backup path for the PC-without-internet case is accepted (the child asks nothing and the limit does not apply).

### Later: family members without a PC (not built; the schema does not block it)

The owner wants, later, relatives in the group chat and a way to message whoever is using the PC. What each would need, and why project 5 leaves the door open:

| Need | What it takes | Already true after project 5 |
|---|---|---|
| A relative joins | The admin creates an **invite** (same shape as a link token: 20 random bytes, hashed, short life, QR plus 6-digit code, fragment URL) that names a role `member` and the conversations to join. The invite page asks for a display name and creates the person | `chat_person.role` can be `member`; `chat_conv`/`chat_member` do not care who the person is; the link-redeem machinery (token, code, rate limits, `devices` cookie) is reused, not rewritten |
| How a relative signs in | A **device** cookie like a child's phone (default), or a **passkey** of their own: `passkeys.person_id` already exists and `Authenticate` returns a person, so the login handler only needs to accept more than one passkey owner | Both methods hang off the person; nothing reads `child_sid` in the core |
| Direct chats between any two people | `chat_conv.kind='direct'` with key `direct:<a>:<b>`; the family policy adds the admin as an observer (a parental rule, not a schema rule) | Yes; project 5 only creates admin–child directs |
| Members' rights | A per-role `Policy`: no PC snapshot, no cards, no quick actions, no ask forms (those are family-layer kinds and routes, hidden unless the role is `child` or `admin`) | Cards, snapshots and quick actions are in `family`, not in the core |
| Messaging "whoever is on the PC" | A pseudo-recipient resolved by a family hook: it posts into the active child's direct chat (or the group) and the PC pushes a pop-up through `prompt/send`. The snapshot already says who is active | `fam_snapshot.active`; the hook point is `OnMessage` |
| Notifications for a relative | Same Web Push, same quiet hours (`chat_person_pref`) | Generic |
| Removing a relative | `chat_person.disabled_at`, revoke their devices; their messages stay until retention | Same columns as a removed child |
| A member's own PIN, name, language | `chat_person_pref` and `display_name` | Present |

Two small schema notes: `devices.child_sid` is `NOT NULL` today, so a member's device would store an empty string until a one-time table rebuild (the table is tiny) drops the constraint; and the `pc_id` on conversations is deliberately not in the core tables, so one family on several PCs does not need a migration either. Nothing found in the schema blocks any row above.

### Later: LAN emergency mode (not built, and not an automatic failover)

Chat stays **single-source on the VPS**. There is no LAN chat server and nothing switches to one when the VPS is down, for two reasons: two stores would need merging, and the LAN address is a different browser origin from the VPS domain, so the child's cookie, the push subscription, the installed PWA and the passkeys (bound to the domain) would not exist there. A later option is a **limited page on the PC for the home Wi-Fi** that can only send requests and short messages: they are written to a local outbox on the PC and forwarded to the VPS (as the same `clientId`-keyed messages and asks) when it is back, so the VPS is still the only store. Until then the existing LAN `/request` portal and Telegram are the fallbacks (decision 38). Project 5 only keeps this possible: ids are client-generated and idempotent on the server, and the PC already speaks the tunnel protocol in the other direction.

### Later phase: voice calls (sketch only)

What it needs: WebRTC in the same chat page (`getUserMedia`, `RTCPeerConnection`, Opus audio); signalling over the existing `/ws/chat` socket with new `call.*` frames (`call.invite`, `call.accept`, `call.offer`, `call.answer`, `call.ice`, `call.end`) addressed to a conversation; a STUN/TURN server (**coturn**) because mobile and home NATs often block direct paths; short-lived TURN credentials minted by the VPS (HMAC "REST API" scheme, `GET /api/chat/turn` for a signed-in principal, shared secret in `server_kv`).

Fit on this VPS (2 GB, 2 cores): coturn idles at roughly 20–40 MB and uses little CPU for audio. Opus voice is about 32 kbps per direction, so a relayed 1-on-1 call is about 80–100 kbps both ways through the server, about 40–45 MB per hour; most calls go direct (STUN only) and cost the server nothing. A group call as a mesh of up to 4 people means each phone uploads three streams (about 100 kbps), fine on mobile data for audio. Traefik cannot carry TURN's UDP relay range, so coturn runs as its own Dokploy service on the host network with UDP 3478 plus a narrow relay range (for example 49160–49200) and TLS on 5349; those ports are opened in `ufw` and nowhere else. An iPhone PWA can receive the invite only as a push notification (no CallKit, no ringing when locked), and Android shows a high-urgency notification.

What the chat design leaves room for now: frame types are namespaced and unknown `t` is ignored (reserved `call.*`); conversation ids double as call rooms; `chat_msg.kind='system'` can carry "Panggilan tak terjawab"; push supports `urgency` and a `requireInteraction` flag; `devices.kind` and a per-conversation `chat_member` already identify who may join; `GET /api/chat/turn` is reserved; the CSP keeps `connect-src 'self'` and will add the TURN host only then. Nothing in project 5 depends on it.

## Security

**Threat model additions** (project 4's table still applies):

| Who / what | Attempt | Why it fails, or what we accept |
|---|---|---|
| Child | Reads another child's DM or the admin's other chats | Every REST and WebSocket operation checks `chat_member` (and `Policy`) for the caller's person; conversation and message ids from the client are never trusted. A test enumerates routes with two children |
| Child | Sends as a sibling or as the admin | Sender comes from the cookie, not the body |
| Child | Reads an image by guessing a URL | 128-bit ids plus a session plus membership; a sibling's session gets 404 |
| Child | Uploads a harmful file (script in SVG, polyglot, huge image, zip bomb) | Magic-byte allow-list of WebP and JPEG only, header-only decode, 2048 px and 1.5 MiB caps, fixed response `Content-Type`, `nosniff`, metadata chunks stripped; images are served from the same origin but cannot execute |
| Child | Stored XSS through a message | Text only, rendered with `textContent`; strict CSP (no inline script) |
| Child | Floods chat or fills the disk | 20 messages a minute, 30 images a day per child, `storage_low` at 10% free, retention, 4 concurrent uploads, WebSocket cap |
| Child | PIN guessing on a shared phone | 5 tries then a 15-minute lock per child, `argon2id`, counter not reset by another device |
| Cross-site page | Opens the WebSocket with the child's or admin's cookie (CSWSH) | Upgrade requires `Origin` equal to `PCS_ORIGIN`; cookies are `SameSite=Strict`, `__Host-` |
| Child | Steals a push subscription or subscribes a URL they control to read the admin's pushes | Subscribe needs the caller's own session; the endpoint host must be on the push-service allow-list; a subscription belongs to one owner and is deleted on logout/revoke |
| Child at the PC | Calls `/api/agent/chat/open` for a sibling | The SID is the TCP owner of the Agent's connection; no name or SID is read from the request |
| Anyone in the same Windows session | Opens the PC session token | 60 s, single use, fragment only; worst case is acting as that child |
| Sibling | Gets the child's PC-session cookie | Expires in 12 h; revocable; does not count as a phone |
| Admin's phone lost | Someone opens the PWA | Passkey login needs the fingerprint; "Keluar dari semua perangkat" revokes sessions (P4) |
| Anyone who borrows an unlocked phone | Reads unsent drafts in the outbox | Outbox is cleared on logout, revoke and PIN lock; it holds only what the user typed and is per origin |
| Retry storm or replay of a send | Duplicate posts or asks | `clientId` is unique per sender (messages) and per person (asks); a retry returns the first answer |
| Parent reading messages | Child unaware | A fixed line in every conversation: "Orang tua dapat membaca semua obrolan." (decision 10) |
| **VPS compromised** | What changes in project 5 | P4's list still holds (the attacker can call the allow-listed PC routes). **New:** the attacker reads the whole chat history and image folder (up to N months), the push subscriptions and the VAPID private key (so they can send pushes to existing subscribers), and the PIN hashes. They still cannot read passkeys, run code on the PC, or reach any other PC port. Mitigations: retention keeps the pile small, images are metadata-stripped, previews can be hidden, the database and images are on the VPS disk (enable provider disk encryption), `pcserver push rotate-keys` after a rebuild. Accepted: chat is not end-to-end encrypted (decision 12) |

**Headers.** `SecurityHeaders` becomes per-route. Default stays `default-src 'self'`. The chat pages and `/pc` add `img-src 'self' blob: data:`, `connect-src 'self'` (the WebSocket is same-origin; the header also lists `wss://<domain>` explicitly for browsers that do not map `'self'` to `wss:`), `worker-src 'self'`, `manifest-src 'self'`, `frame-ancestors 'none'`, and still no inline script or style. `/api/chat/img/*` also sets `Content-Security-Policy: default-src 'none'; sandbox`.

**Rate limits** (added to P4's, in memory by client IP or principal): `/ws/chat` upgrade 10 per minute per IP; messages 20 per minute per sender; image uploads as above; `POST /api/fam/ask` 6 per hour per child; `push/subscribe` 10 per hour; `pin/unlock` as above; `pcsession/redeem` 10 per 10 minutes per IP; `admin-create` counted with the 5-per-hour link limit.

**Logging.** Message bodies, image names, push endpoints, PINs and tokens are never logged. Metrics logged: counts, sizes, durations, error codes.

## Testing without a VPS, a phone or a Windows child

- **Go** (`go test ./... -race` in `server/`): `httptest` plus `coder/websocket` clients as a fake phone, a second child and the admin. Fake clock for retention, quiet hours, token expiry and cooldowns. A fake push service (`httptest.Server`) receives encrypted requests; the test decrypts them with the subscriber's keys to check payload and headers (`TTL`, `Urgency`, `Topic/tag`). Image fixtures are generated in the tests (JPEG via `image/jpeg`; a small committed WebP, a truncated WebP, a JPEG with GPS EXIF, an SVG, a PNG renamed `.webp`). Disk usage uses an injected `Statfs`. The fake PC client from project 4 (`internal/tunnel` as a client) sends `fam.snapshot`, `fam.card.upsert`, answers forwarded `resolve-request`, and drops its connection to prove queued asks.
- **.NET** (`dotnet run --project tests/ParentalControl.Tests`): `Phase5/*` self-checks for `LinkGate` and `ChildAllowance` (every mode, tunnel up/down, restart before connect, bonus grants, link-screen time not counted), the card mapping (`ChatBridge` with a fake `ITunnelRpc`), `chat/open` identity (a fake `ResolveCallerSid`), and a guard that the 14 call sites no longer call `ChildStatus.Total` for enforcement. The end-to-end check starts the real Go server (dev TLS) when `go` is on the PATH and walks: pair → link → ask while off → reconnect → card pending → admin approve → card approved.
- **Outbox and monitor**: node tests drive the outbox with a fake IndexedDB adapter, a fake clock and a flaky `fetch` (lost acknowledgement, duplicate delivery, reconnect storms); a Go test posts the same `clientId` ten times concurrently; .NET `VpsHealthMonitor` checks run with a fake HTTP handler, a fake tunnel state, a fake clock and a fake Telegram sender (one alert, one recovery, nothing under the threshold, nothing without internet, restart mid-outage).
- **UI**: `UiSmoke` renders the link window (Required and Remind), the full-screen cover and the Agent's chat entries; the PNGs are opened and checked at 125% scale.
- **JS**: `node --check` on every `.js`; node tests for the pure modules (image sizing loop, conversation grouping and date separators, `portalMode`, the service worker's fetch decisions with fake `fetch`/`caches`, install-flow state machine); i18n key parity for the VPS pages and the PC web; the existing guards (no `innerHTML`, no `alert/confirm`, forbidden CSS).
- **No Docker anywhere.** The Dockerfile is checked by reading it and `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`; the image is built only by GitHub Actions.
- Manual checks need the real VPS, an Android phone, ideally an iPhone, and a child account: the plan ends with that checklist.

## Repo layout (additions)

```
server/internal/chat/            GENERIC core: persons, conversations, members, messages, hub (WebSocket), images, retention, storage stats, pin, kind registry, hooks, embedded UI
server/internal/push/            GENERIC: VAPID keys, subscriptions, sender pool
server/internal/family/          PARENTAL adapter: Authenticate wiring, family policy, card/system kinds, cards, snapshots, quick actions, pc sessions, link rules, queue bridge
server/internal/store/migrations/005_chat.sql
server/internal/web/pages/chat.html, pc.html, install pages, assets/chat/*, assets/icons/*, sw.js, manifest
server/cmd/pcserver/push.go      `pcserver push rotate-keys`
src/ParentalControl.Core/Links/  LinkGate, ChildAllowance, child_link_state repository
src/ParentalControl.Service/Tunnel/VpsHealthMonitor.cs   Telegram alert when the VPS is unreachable
src/ParentalControl.Service/Chat/ ChatBridge (snapshots, card upserts, unread), PcSessionEndpoints
src/ParentalControl.Agent/       LinkCoverWindow, chat entries, link auto-open, unread badge
```

## Decisions

Everything here is the owner's call. The recommendation is what the plan builds unless told otherwise. Rows 1–2 and 22 are the three largest design choices; the rest are tuning.

| # | Question | Recommendation |
|---|---|---|
| 1 | Real-time transport | One WebSocket per open app, REST catch-up on every connect and as polling fallback (SSE rejected: one-way and a second send path; polling alone is too slow) |
| 2 | Where chat is hosted | On the VPS, not behind the tunnel; the PC keeps rules and approvals and pushes mirrors |
| 3 | Retention default and options | 3 months; admin picks 1, 2, 3, 6 or 12; no "never" (40 GB disk); runs daily 03:40 after the backup |
| 4 | Retention for photos vs text | Same N for both. A separate shorter period for photos only if the disk fills (the storage screen shows the trend) |
| 5 | Max image | Phone targets ≤ 300 KB at 1600 px; server hard limit 1.5 MiB, 2048 px longest side, thumbnail ≤ 150 KB; 30 images a day per child |
| 6 | Image formats | WebP, JPEG as the Safari fallback; no PNG, GIF, SVG, HEIC; server strips metadata chunks |
| 7 | Message limits | 2000 characters, 20 messages a minute per sender |
| 8 | Group membership | The admin plus every active child on the PC; a new child sees history from the day they join; a removed child's conversations become read-only until retention; no per-child mute of the group on the server (the phone may mute notifications locally) |
| 9 | Admin identity in chat | One identity shown as "Orang tua" (renamable in Settings, e.g. "Papa & Mama"); the system does not tell parents apart (as in P4) |
| 10 | Admin reads every conversation | Yes (decided), with a fixed visible line in each conversation: "Orang tua dapat membaca semua obrolan." The child is never surprised |
| 11 | Deleting messages | Admin can delete any message (a tombstone with "Dihapus oleh orang tua", image file removed). A child can delete their own within 15 minutes; it disappears for other children, and the admin still sees the original, marked "dihapus anak", until retention. No editing |
| 12 | End-to-end encryption | No: the admin must read everything and the PC must act on cards. State the VPS-compromise consequence in the security section and enable disk encryption on the VPS |
| 13 | Reactions, typing indicator, search | Not in v1 |
| 14 | Read receipts | Always on, not a setting. DM: "Dibaca". Group: "Dibaca n/m" |
| 15 | Reply-to | Yes: quotes the first line of the original; a reply to a purged or deleted message shows "Pesan tidak tersedia" |
| 16 | Push on Android | Yes, with the notes in the table (needs Play Services; ask the user to exempt the app from battery limits) |
| 17 | Push on iOS 16.4+ | Build the same code path; installed PWA only; best effort. Test only if an iPhone is available; do not promise it in the UI beyond the install steps |
| 18 | Push content | Sender name plus the first 80 characters; "Foto" for images; each device can switch on "sembunyikan isi" in the app |
| 19 | Quiet hours | Children 21:30–06:30 by default (no push, messages still arrive); the admin none; set per child in Settings; admin cards and a "Pesan penting" flag from the admin ignore quiet hours |
| 20 | Push batching and lifetime | Coalesce a conversation within 10 s, TTL 24 h, skip when a visible socket exists, drop a subscription on 404/410 or 5 failures |
| 21 | VAPID keys | Generated on first start, stored in the database (backed up), subject from `PCS_VAPID_SUBJECT` (default the origin), never rotated unless `pcserver push rotate-keys` is run |
| 22 | How the PC opens chat | The Agent asks the service for a 60-second token (SID from the TCP owner), which opens the VPS pages in the child's browser as a `pc` device (A above). Not WebView2, not a LAN proxy |
| 23 | Which browser on the PC | `msedge --app=<url>` when Edge is installed, else the default browser. Revisit if Edge app mode is blocked by policy |
| 24 | Admin on the PC | Not signed in automatically; the admin uses a passkey (Windows Hello) on the VPS like on a phone. The Agent refuses `chat/open` for administrators |
| 25 | Unread badge on the PC | The VPS tells the PC `fam.unread`; the Agent shows a dot on the tray icon and widget and a count in the menu |
| 26 | Cards while the PC is off | A child's ask is queued (P4 rules) and shown as "Dikirim saat PC menyala". The admin's decisions and quick actions are not queued: buttons are disabled with "PC mati" and decide when it is back |
| 27 | Source of truth | PC for rules, requests, turns, usage; VPS for messages, devices, snapshots; the PC's answer always wins a conflict |
| 28 | Snapshot cadence | On connect, on change, and every 60 s while a child is signed in; the page prints "per HH:mm" when older than 2 minutes or the PC is off |
| 29 | "Minta libur" | A `schedule_change` for a chosen date using an admin template (default 480 minutes, 07:00–22:00); no new concept on the PC |
| 30 | Partial approval of schedule asks | Add optional `minutes`, `start`, `end` to `resolve-request` for `schedule_change` (small PC change); extension partial approval already exists |
| 31 | Turn escalation card | Created in the requester's DM when `TurnWorker` reports `Escalated` (refused, or 5 minutes without an answer, the existing rule); Telegram still sent |
| 32 | Quick actions | +15 / −15, lock, pop-up message through the existing admin routes; a system line is added to the DM; they need the PC to be on |
| 33 | Mandatory link defaults | Required for every child; 15 free minutes; cover goes to logoff after 3 minutes without input; the link window reopens every 10 minutes while unlinked in Required mode (closing it never counts as "Nanti") |
| 34 | Fail-open when the VPS is unreachable | As agreed. Add an admin-visible event "Batas HP dilewati: VPS tidak terjangkau" so unplugging the network is not silent. Known bypass; accepted because a child without internet cannot chat either |
| 35 | One phone per child | Active cap 1 for phones; a second link is `pending` with a card; approval revokes the old phone atomically; pending expires after 7 days |
| 36 | Admin-created link | VPS-native, works with the PC off, 10-minute life, QR plus 6-digit code on the admin's screen only, never sent in chat |
| 37 | PIN | Set by the admin per child, 4–6 digits (minimum 4), `argon2id`, 5 wrong tries lock the child for 15 minutes, unlock lasts 30 minutes idle. It stops a sibling at a shared phone; it is not a defence against a longer theft |
| 38 | Telegram and the LAN portal in project 5 | Both stay as fallbacks, unchanged in behaviour (the picker aside), until chat is proven stable. Retirement conditions are listed under Migration |
| 39 | LAN phone without a VPS | Cannot ask for time (no picker, no identity). The PC can. Accepted consequence of dropping the picker; confirm |
| 40 | App name and icons | `name` "Parental Control Keluarga", `short_name` "Keluarga"; icons from the existing brand mark, ink background with the gold mark, plus a maskable variant |
| 41 | Disk warning | Amber under 20% free, red and uploads refused under 10% |
| 42 | Voice calls | Not built; reserved (frames, route, CSP, push flags). Coturn on its own Dokploy service when it is time |
| 43 | New dependencies | `webpush-go` (or ~200 lines by hand), `golang.org/x/image` (WebP header decode), `golang.org/x/crypto/argon2` (already pulled by `x/crypto`); the first task checks they resolve and the linux CGO-off build still passes |
| 44 | RAM | Budget +25–40 MB over today's 30 MB idle: WebSocket cap 50, 64 KiB per socket, uploads streamed to disk, 4 at a time, no pixel decoding on the server, push pool 4. Measure in the manual checklist (`docker stats` in Dokploy, not on this PC) |
| 45 | Does a `member` role exist in project 5 | Schema and core support: yes (`chat_person.role`, per-person sign-in credentials, generic conversations). UI and any way to create a member: no. The only roles created are `admin` and `child` |
| 46 | Package split | `internal/chat` + `internal/push` are generic and import nothing parental; `internal/family` is the adapter. A Go test fails the build if the core imports `auth`, `devices`, `tunnel`, `app` or `family`, or names `sid`/`child`/`grace`/`turn`/`queue` in non-test code |
| 47 | Offline outbox | Yes (decided): IndexedDB on the phone, client-generated id, clock icon, send on reconnect/visible/online, server de-duplicates by that id; 50 items, 10 images, asks expire after 24 h, messages older than 7 days ask "Kirim ulang?"; cleared on logout, revoke, PIN lock; nothing is sent while the app is closed |
| 48 | VPS health monitor | Yes (decided): PC service checks tunnel + `GET /healthz?deep=1` every 60 s; one Telegram alert after `vps_alert_minutes` (default 5, 0 = off) and one recovery message per outage; paused when the PC itself has no internet; state kept across restarts. Dokploy's restart policy and the image `HEALTHCHECK` stay the first line |
| 49 | LAN emergency mode | Not in project 5 and never an automatic failover: chat is single-source on the VPS (two stores, and a different origin loses cookies, push, the installed PWA and passkeys). Later option: a limited LAN page that sends requests and short messages to a PC outbox and forwards them to the VPS when it is back |

## Verification

- `go vet ./...`, `go test ./... -race -count=1`, `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` in `server/`; `dotnet build ParentalControl.slnx -c Debug` (0 errors), `dotnet run --project tests/ParentalControl.Tests -c Debug` ending `ALL ASSERTIONS PASSED`, `dotnet run --project tests/ParentalControl.UiSmoke -c Debug -- <empty scratch folder>` exit 0; `node --check` on all `.js`; i18n parity.
- The end-to-end self-check described under Testing.
- A manual checklist (real VPS, Android phone, optional iPhone, child account) ends the plan and is handed to the owner unticked.
