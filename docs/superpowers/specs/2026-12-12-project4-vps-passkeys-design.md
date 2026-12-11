# Project 4: VPS, passkeys and phone linking

Date: 2026-12-12 · Roadmap: [Parental Control v2](https://claude.ai/artifact/4L39i9hG1YP3ViMg36GVD9), project 4 of 5 · Builds on `main` (projects 1–3 merged)

## Intent

Put one HTTPS entry point on a small VPS. Parents sign in with a passkey, a child's phone is linked once and then needs no password, and the home PC stays behind the router: it connects **out** to the VPS. When the PC is off the VPS says so and queues what a child asks.

## Goals

1. A Go server (`server/`, one static binary) with automatic HTTPS, SQLite, passkey login, and a tunnel endpoint for the PC.
2. The .NET service opens one outbound WebSocket tunnel and serves admin and portal requests received through it.
3. Admin sign-in by passkey, with "remember this device" (30 days) kept in a database. The same persistence for the existing home-network TOTP login.
4. Phone linking by QR from the Agent; per-child device list, "new phone linked" notice, revoke.
5. "PC sedang mati" page and an offline queue for child requests.
6. Deployment, backups, tests that need no real VPS.

## Non-goals

- Family chat, push notifications, PWA install (project 5). This project leaves room: the server has a `chat_` table prefix reserved, a `notify` seam and a device identity that chat will reuse.
- Admin actions while the PC is off, except revoking devices and passkeys (the VPS owns that data).
- Telegram or push sent *by the VPS* (decision 9).
- Multiple PCs or multiple families on one VPS. The schema carries a `pc_id` so it is possible later; the UI assumes one.
- Replacing `/request` on the home network. The LAN portal and LAN TOTP login keep working as today.
- Shipping a release (releases wait until all projects are done).

## Facts from the code that the design depends on

- The web is Kestrel, `ListenAnyIP(5050)`, plain HTTP (`WebServerHost.cs`). Admin auth is `pc_admin_session`, a random token in an in-memory `HashSet`, 12 h, `HttpOnly`, `SameSite=Strict`, no `Secure`. **When TOTP is not enabled, `CheckAuth` lets everyone in.** A tunnelled request must never use that rule.
- `/api/agent/*` is "loopback only" by trust. Any process on the PC, in any Windows session, can call it. Tunnelled requests arrive from loopback too, so `RequestState.ResolveRequestUser` would treat a phone on the internet as "this PC". Both facts need fixing (see PC side).
- The portal picks a child from `?user=` and a body `username`, and the phone remembers the pick (`pc.me`). Anyone can pick a sibling. That stays on the home network and is replaced by device identity on the VPS.
- Telegram is the only parent notification channel today, and it lives on the PC.
- `QRCoder` is already referenced by `ParentalControl.Core`.
- The installer sets no ACL on `C:\ProgramData\ParentalControl`. A standard child account can probably read the database, which holds the TOTP secret and will hold the VPS secret. This is an existing weakness; project 4 makes it matter, so it is fixed here (decision 10).
- Go 1.27.1 is installed on this PC (`go version`). Node 26 is present for the JS gates.

## Architecture

```
 phone / parent browser ──HTTPS──▶  VPS  (Go, pcserver)  ◀──wss, outbound──  home PC service (.NET)
                                     │  passkeys, sessions, device keys,            │ loopback only
                                     │  link tokens, queue, SQLite                  ▼
                                     └─ proxies allow-listed requests ──▶  Kestrel :5050 (unchanged UI)
```

The PC stays the source of truth for rules, schedules, requests and the admin UI. The VPS is the front door: it decides **who** is calling and forwards **what** they asked. The admin and portal pages are still the PC's embedded pages, so a service update updates the UI with no VPS deploy.

### Tunnel: recommendation = WebSocket from the service

| | WireGuard | frp | **WebSocket from the service** |
|---|---|---|---|
| Needs on the PC | Driver + a second Windows service, admin rights | A separate `frpc` binary and config to ship and update | Nothing: `ClientWebSocket` is in .NET |
| What the VPS can reach | The whole PC network interface, every listening port | Whatever ports are mapped (raw TCP) | **Only the frames the service chooses to answer** |
| Knows "PC is on/off" | Needs its own probe | Connection state only | Yes: the connection is the heartbeat |
| Queue and identity | Not its job | Not its job | Part of the protocol |
| VPS needs | UDP port, kernel module | frps process | The Go server already there |
| Passes strict Wi-Fi/ISP | UDP can be blocked | TCP, own port | TCP 443 like any web page |
| Cost of ours | Little code, much ops | Little code, extra moving parts | A small protocol we own and test |

Chosen: **WebSocket.** Smallest blast radius (an attacker with the VPS gets API calls, not a network route into the home), no new software on the PC, and presence and queueing come for free. The cost is that we write about 400 lines of framing on each side, which the tests cover.

### Tunnel protocol

- URL `wss://<domain><PCS_TUNNEL_PATH>` (default `/tunnel`). Header `Authorization: Bearer <pc_secret>`, `X-PC-Version: 1`. One tunnel per PC: a new connection replaces the old one (old gets close code 4000).
- Messages are JSON text, one per WebSocket message, at most 6 MiB. Bodies are base64 and at most **4 MiB** (a screen capture fits). No streaming, no WebSocket or SSE pass-through (chat is hosted on the VPS itself, not the PC).
- Liveness: the VPS pings every 20 s; no pong in 45 s drops the tunnel and the PC counts as off. The PC reconnects with backoff 1 s → 60 s, jittered.

| Direction | Message | Fields |
|---|---|---|
| PC→VPS | `hello` | `v`, `appVersion`, `children: [{sid, name}]` (sent again whenever children change) |
| VPS→PC | `welcome` | `v`, `serverTime`, `queued` (count) |
| VPS→PC | `req` | `id`, `method`, `path`, `query`, `headers` (allow-list: `content-type`, `accept-language`, `if-none-match`), `body`, `identity` |
| PC→VPS | `res` | `id`, `status`, `headers` (`content-type`, `cache-control`, `etag`, `location`), `body` |
| both | `call` / `reply` | RPC: `id`, `op`, `args` / `id`, `ok`, `data`, `error` |
| VPS→PC | `queue` | `seq`, `childSid`, `kind`, `payload`, `createdAt` |
| PC→VPS | `ack` | `seq`, `result: applied \| dropped`, `code?` |

`identity` is `{ role: "admin" }`, `{ role: "child", childSid, deviceId }` or `{ role: "anon" }`. RPC ops: PC→VPS `link.create`, `devices.list`, `devices.revoke`, `passkeys.list`, `passkeys.remove`, `enroll.create`; VPS→PC `device.linked`, `device.revoked`, `admin.session.started`.

### What each side answers

| VPS answers itself | VPS forwards to the PC (identity attached) |
|---|---|
| TLS, `/healthz`, rate limits | `/admin`, `/api/admin/*`, `/assets/*`, `/request`, `/api/request*`, `/api/turn*` and `/` |
| `/tunnel`, `/api/pc/pair`, `/api/pc/enroll` | |
| `/auth/*` (passkey login, logout, session), `/enroll`, `/link` and their `/api/vps/*` calls | |
| `/v/*`: its own login, enroll, link, unlinked and "PC sedang mati" pages | |
| Queueing a child request while the PC is off | |
| The device and passkey lists when the PC is off (read, revoke) | |

Anything not in the right-hand allow-list is a 404 on the VPS. `/api/agent/*` is never forwardable, and the PC re-checks the same allow-list when it receives a `req` (defence in depth).

Decisions per route on the VPS:

- `/admin` and `/api/admin/*`: need a valid admin session, else the login page (HTML) or 401 (API). PC off → `/v/offline.html` (HTML) or 503 `{code:"pc_offline"}` (API). State-changing methods also need the CSRF check.
- `/request`, `/api/request*`, `/api/turn*`: need a device cookie (child) or an admin session. No identity → `/v/unlinked.html` ("Phone not linked: open the Agent on the PC and pick Hubungkan HP"). PC off → the VPS answers `GET /api/request/state` itself with `{ pcOffline: true, queued: [...] }` and queues `POST /api/request` (see Offline queue); turn requests answer `{code:"turn.pc_off"}`.
- `/assets/*`: public, forwarded without identity; PC off → 503 plain text.

### PC side

- **New `TunnelWorker`** (service) owns the connection and the pairing settings. It is idle when `vps_enabled` is false.
- **Loopback delivery.** A `req` is replayed with `HttpClient` against `http://127.0.0.1:<port>` with two headers: `X-PC-Tunnel: <per-process secret>` and `X-PC-Identity: <base64 json>`. Middleware at the very start of the pipeline: strips both headers from every request that is not (loopback **and** carrying the right secret). So a LAN client cannot claim an identity, and the secret never leaves the process.
- **Identity rules** for tunnelled requests:
  - `admin` → authenticated, even if `totp_enabled` is false. `anon`/`child` → `/api/admin/*` is 401.
  - `child` → the portal's user is the linked child; `?user=` and body `username` are ignored and overwritten. `IsAdminTesting` is false.
  - "Is this request from this PC" is false for every tunnelled request.
- **Agent link calls.** `/api/agent/link/start` and `/status` identify the caller from the Windows session that owns the TCP connection (client port → PID → session → SID; `GetExtendedTcpTable`), not from a body field, so one child cannot start a link for a sibling who is signed in on the same PC. Only restricted users may link.
- **Admin sessions on the home network** move from the in-memory set to a table `admin_sessions` (hashed token, expiry, remember flag). Login page gets "Ingat perangkat ini (30 hari)". Without it, a session lasts 12 h and survives a service restart. Failed TOTP logins are rate-limited (5 per 5 minutes per client IP).
- **Data directory ACL**: SYSTEM and Administrators only (installer and service start, skipped when `PARENTAL_CONTROL_DATA_DIR` is overridden).
- **New settings**: `vps_enabled`, `vps_url`, `vps_secret` (DPAPI `LocalMachine`; never returned by any API), `vps_notify_new_session`. Event types: `VPS_CONNECTED`, `VPS_DISCONNECTED`, `DEVICE_LINKED`, `DEVICE_REVOKED`, `ADMIN_VPS_SESSION`.
- **Admin UI** (web Pengaturan): a "Perangkat" section (per child: name, linked date, last seen, revoke; data from `devices.list` RPC), "Passkey" section (list, add via QR, remove). Notices: a Telegram message and a Beranda strip "HP baru terhubung ke akun X" when `device.linked` arrives. These sections work from the home network too, through the tunnel RPC, so there is one UI.
- **WPF setup app**: a "Hubungkan VPS" card on the status page (and an optional line in wizard step 3): address and pairing code → pair → shows connected state, "Putuskan" (clears the secret) and "Buat tautan passkey" (QR for the first admin passkey).
- **Agent**: tray and widget menu "Hubungkan HP" opens a window with the QR, a 2:00 countdown, "Menunggu HP…" → "Terhubung" and a regenerate button. Hidden for a child already at the device cap (5 per child).
- **Portal (`request.js`)**: on the VPS it never shows "Saya:" (identity decides); shows the child's name. When `pcOffline`, it shows "PC sedang mati" with the queued asks and disables turn requests. LAN behaviour is unchanged.
- `WebAddress`/`WPF "Buka dashboard web"` opens the VPS URL when paired and connected, else the LAN URL.

## Design

### 1. Pairing the PC with the VPS

1. On the VPS: `pcserver pair --name "Rumah"` prints a one-time code (`XXXX-XXXX-XXXX`, 60 bits, valid 15 minutes, 5 wrong tries kill it). Needs SSH, so only the person with VPS access can pair.
2. In the WPF app (elevated): address `https://pc.example.com` + code → `POST /api/pc/pair {code, name}` over TLS.
3. The VPS replies **once** with `pc_id` and `pc_secret` (32 random bytes, base64url) and stores only `SHA-256(secret)`. The app writes `vps_url`, `vps_secret` (DPAPI), `vps_enabled=true`. The service notices within 10 s and connects.
4. Rotation or loss: `pcserver pair` again with `--replace` (old secret dies, the tunnel drops). "Putuskan" on the PC just forgets the secret locally; the VPS still lists the PC until `pcserver pc revoke`.

### 2. Passkeys

- Library **`github.com/go-webauthn/webauthn`**. RP ID = `PCS_DOMAIN`, origin = `https://<domain>` (or `PCS_ORIGIN` for dev). Discoverable credentials, `userVerification: required`, attestation `none`, algorithms ES256 and RS256 (what phones and Windows Hello offer).
- One admin identity (`admin_user`, fixed WebAuthn user handle). Any number of passkeys; the UI nags until there are at least two (phone plus a spare), because the only recovery paths need home or SSH access (below). Two parents simply register one each: the system does not tell parents apart.
- **Bootstrap (first passkey).** An enrolment token is the only way to add one: 20 random bytes, stored hashed, 10 minutes, single use, put in the URL **fragment** (`/enroll#<token>`) so no log or referrer sees it. Four ways to get a token, none of them reachable by a child:
  1. `pcserver admin-invite` on the VPS (SSH). This is the first-run path.
  2. WPF app "Buat tautan passkey" (elevated; calls `POST /api/pc/enroll` with the PC secret).
  3. Web admin, signed in by LAN TOTP or an existing passkey: "Tambah passkey" (RPC `enroll.create`).
  4. Never: the unauthenticated loopback API (a child's process could call it).
- **Login.** `/v/login.html` → `POST /auth/login/begin` → WebAuthn assertion → `POST /auth/login/finish` with `{remember}` → cookie. Challenges live 5 minutes in memory, single use; the sign counter is checked and a clone warning is logged.
- **Lost passkey.** Lost phone with a second passkey: sign in with it and remove the lost one. No passkey left: at home use LAN TOTP (still there) and "Tambah passkey"; away from home use `pcserver admin-invite` over SSH. All sessions are revoked by `pcserver sessions revoke --all` or by removing a passkey. No e-mail or SMS reset exists, on purpose.
- **TOTP.** Not accepted on the VPS (6 digits on the open internet is the weakest link). It remains on the home network exactly as today.
- Passkeys that sync through a cloud account (Google, Apple) follow that account. Advice shown on the enrol page: use the parent's own account, never a family tablet a child can sign in to.

### 3. Sessions, cookies, CSRF

- Admin cookie `__Host-pc_admin`: 32 random bytes, `Secure; HttpOnly; SameSite=Strict; Path=/`, no `Domain`. Stored hashed with `expires_at`, `remember`, user agent, last IP prefix.
- Lifetime: without "remember" 12 h absolute; with it **30 days absolute** (no sliding; one fingerprint tap renews it). Logout and "sign out everywhere" delete rows. A service or VPS restart does not end a session.
- Device cookie `__Host-pc_device` (child): 32 random bytes, same flags, `Max-Age` 400 days (the browser cap), refreshed on use. The server forgets a device idle for more than `PCS_DEVICE_IDLE_DAYS` (default 180).
- CSRF: every POST/PUT/DELETE on the VPS requires `Origin` equal to the site origin (fall back to `Sec-Fetch-Site: same-origin`), plus `SameSite=Strict`. `GET` never changes state; `logout` becomes `POST` on the VPS.
- Headers: `Strict-Transport-Security` (1 year), `Content-Security-Policy: default-src 'self'` (no inline script; the existing pages already use modules), `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`. Cookies and `Authorization` are never forwarded to the PC.
- Forwarded request bodies over 1 MiB (4 MiB for responses) are refused.

### 4. Linking a child's phone

1. The child, signed in to Windows, opens the Agent and chooses **Hubungkan HP**. The service resolves the caller's Windows user (see PC side) and sends RPC `link.create {childSid, childName}`.
2. The VPS creates a token (20 random bytes, base32), stores `SHA-256`, expiry **now + 2 minutes**, `used_at` null, replacing any older open token for that child. It returns `https://<domain>/link#<token>`. The Agent draws it as a QR (QRCoder, already in Core).
3. The phone's camera opens the URL. `/link` is a VPS page: it reads the fragment, asks "Hubungkan HP ini ke akun {name}?" with an editable device name (default from the user agent, e.g. "Android Chrome") and a button. The button **POST**s `{token, deviceName}`. Opening or prefetching the link changes nothing.
4. `POST /api/vps/link/redeem` consumes the token in one statement (`UPDATE … SET used_at=now WHERE hash=? AND used_at IS NULL AND expires_at>now`). Success creates a device (32 random bytes; SHA-256 stored), sets `__Host-pc_device`, and sends `device.linked` to the PC. Any failure answers the same generic "Kode kedaluwarsa, buat lagi di PC".
5. The PC records `DEVICE_LINKED`, sends a Telegram message "HP baru terhubung ke akun X ({device name})", and shows the Beranda strip. The Agent window switches to "Terhubung".
6. Revoke: the admin presses **Cabut** (web Perangkat section, or `/v/offline.html` when the PC is off). The VPS marks the device revoked at once (every later request gets 401 and the cookie is cleared) and sends `device.revoked` so the PC logs it. Revocation never depends on the PC being up.
7. Limits: 5 active devices per child (the 6th link attempt is refused with a clear message), 5 link tokens per child per hour.

A scanned QR binds a phone to **the account whose screen showed it**. The roadmap accepts this; the controls are the 2-minute single-use token, the notice, the list and revoke. A setting `link_requires_approval` (default off, decision 3) would hold a new device as `pending` until the admin approves it.

### 5. Offline queue

What is queued: only `POST /api/request` (time or schedule asks) from a **linked child device** while the PC is off. Turn requests are refused when the PC is off (nobody can be at it). Admin actions are not queued (the admin UI is the PC's, and the offline page offers revoke only).

Rules:

- Stored with `seq` (per PC, increasing), `child_sid`, `kind`, `payload` (≤ 2 KiB), `created_at`, `expires_at`, status `queued | applied | dropped`, and the PC's `code` for a drop.
- At most **one open item per child per kind**, 5 per child and 20 in total; extra asks get `request.pending` / a "queue full" code immediately. This matches the PC's one-pending rule.
- On connect the VPS sends `queue` frames in `seq` order, one at a time; the PC submits each through the **same code path as a live request** (child forced from `childSid`, all validation, daily limit, Telegram notice to the parent) and acks. Nothing is ever granted by the queue: it can only create a request the parent still decides. That removes most conflicts.
- Drop rules (`dropped`, with a code the portal shows): older than **24 h**; a time-extension ask whose creation date is not today any more; PC validation refuses it (limit reached, child gone, pending exists, asks disabled); the device was revoked before delivery.
- Acks are idempotent on `seq`. A tunnel that dies between submit and ack makes the PC check "already applied" by `seq` before submitting again (a small `applied_queue` table keeps the last 200 seqs).
- The child sees queued, applied or dropped on the portal state (`queued: [{kind, minutes, createdAt, status, code}]`) for 24 h after resolution.

### 6. Storage on the VPS and backups

SQLite through **`modernc.org/sqlite`** (pure Go, no CGO, so cross-compiling from this Windows PC is one command). WAL mode, one writer, `busy_timeout` 5 s. Tables: `admin_user`, `passkeys`, `admin_sessions`, `enroll_tokens`, `pcs`, `pair_codes`, `children` (mirror of the PC's `hello`), `link_tokens`, `devices`, `queue`, `audit`, `schema_version`. Chat tables will be `chat_*`. Migrations are numbered SQL files embedded in the binary and applied at start.

Everything secret is stored hashed (tokens, device keys, PC secret, pair codes), so the file leaks public keys and metadata only.

Backups: the server writes `VACUUM INTO` copies daily at 03:10 local to `PCS_DATA_DIR/backups/pcserver-YYYYMMDD.db`, keeps 7, and `pcserver backup --out file` does one on demand. The README documents an optional `scp` or `rclone` line for an off-box copy. Restoring a backup restores passkeys and devices; losing everything costs one `admin-invite` and re-linking phones, not the family's data (that lives on the PC).

### 7. Deployment

- **TLS: built-in `autocert` (Let's Encrypt) in the Go binary.** One process, no extra service or config file, fewest RAM and moving parts on a 1 GB VPS. It needs the domain's A record on the VPS and ports 80 (redirect and ACME) and 443 free. If something else already owns 443, run `PCS_TLS_MODE=proxy` behind Caddy instead (the server then listens plain HTTP on loopback and trusts `X-Forwarded-*` only from `127.0.0.1`). Both modes are tested. Other modes: `files` (cert and key paths) and `dev` (self-signed for `localhost`).
- **Configuration is environment only**, in `/etc/pcserver/pcserver.env`: `PCS_DOMAIN=pc.example.com`, `PCS_DATA_DIR=/var/lib/pcserver`, `PCS_HTTPS_ADDR=:443`, `PCS_HTTP_ADDR=:80`, `PCS_TLS_MODE`, `PCS_TUNNEL_PATH=/tunnel`, `PCS_ORIGIN` (dev), `PCS_DEVICE_IDLE_DAYS=180`, `PCS_LOG_LEVEL=info`. No domain or path is in the code.
- **systemd** unit: dedicated user `pcserver`, `AmbientCapabilities=CAP_NET_BIND_SERVICE`, `NoNewPrivileges`, `ProtectSystem=strict`, `ReadWritePaths=/var/lib/pcserver`, `PrivateTmp`, `Restart=on-failure`, `MemoryMax=300M`.
- **Logs**: structured JSON to stdout → journald (`journalctl -u pcserver`). Secrets, tokens, cookies and bodies are never logged; IPs are logged. journald rotation caps size.
- **Update**: build on this PC with `server/scripts/build.ps1` (`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=…"`), `scp` to `/opt/pcserver/pcserver.new`, then `server/deploy/update.sh` (move into place, `systemctl restart`, check `/healthz`, roll back to `pcserver.prev` on failure). Migrations are forward-only and backed up first.
- **Firewall**: `ufw allow 22,80,443/tcp`, nothing else. Sizing: the process should idle near 30 MB.
- The wire protocol has a version (`v`). The server accepts the previous version for one release so the PC and VPS can be updated in either order.

### 8. Security

**Rate limits** (VPS, in memory, token bucket; by client IP unless noted): anonymous 120 requests/min; `/auth/*` 10/min; link redeem 5 per 10 min; `/api/pc/pair` 5 per 15 min and 5 wrong codes kill the code; tunnel connect failures 10/min; per device 60/min; per admin session 300/min. Excess gets 429 with `Retry-After`. Failed passkey logins are logged, five in a row from one IP double the wait.

**Threat model**

| Who / what | Attempt | Why it fails, or what we accept |
|---|---|---|
| Child at the PC | Opens the VPS admin | Needs a passkey on the parent's phone |
| Child at the PC | Calls `/api/agent/link/start` for a sibling | Caller's Windows SID comes from the TCP owner, not from the request |
| Child at the PC | Creates an admin enrolment link | Not reachable: needs SSH on the VPS, the elevated WPF app, or an admin session |
| Child at the PC | Reads the VPS secret or TOTP secret from the data folder | Data directory ACL restricts it to SYSTEM and Administrators |
| Child on the LAN | Brute-forces TOTP | 5 tries per 5 minutes per IP; 6 digits stay a fallback only |
| Child on the LAN | Sends `X-PC-Identity` to port 5050 | Headers are dropped unless loopback with the per-process secret |
| Child | Impersonates a sibling through the VPS | Needs the sibling's device cookie. On the VPS `?user=` is ignored |
| Child | Impersonates a sibling on the LAN portal | Existing weakness, unchanged: the picker. Retires with project 5 |
| Child | Copies own cookie to a sibling's phone, or shows a QR to a sibling | Accepted; notice and device list expose it; revoke ends it |
| Child | Guesses a link token or device key | 160 or 256 bits, 2 minute life, rate limits |
| Anyone on the internet | Enumerates the tunnel | Needs `pc_secret` (256 bits) |
| Anyone | CSRF or cross-site posts to the VPS | `SameSite=Strict`, Origin check, `__Host-` cookies |
| Network observer | Reads traffic | TLS only; HSTS |
| **VPS compromised** | See below | |

**If the VPS is compromised.** The attacker can call every allow-listed admin and portal route as the admin or as any child: grant or take time, lock, read activity and screen captures, link their own phone. They cannot run code on the PC or reach other ports or files (the tunnel only replays allow-listed HTTP to the service, and the service has no shell route). They can read the queue and the passkey **public** keys, not any passkey. Mitigations in this project: Telegram notice for every new admin session that arrives through the tunnel (`vps_notify_new_session`, default on) and for every linked device; "Putuskan" on the PC kills the tunnel at once; rotating the secret with `pcserver pair --replace` after rebuilding the VPS; no Telegram token, TOTP secret or child data stored on the VPS beyond names, SIDs and queued asks. Hardening advice in the deployment guide: SSH keys only, `unattended-upgrades`, `ufw`, no other services. Residual risk we accept: a forged admin identity cannot be told from a real one by the PC.

**Ceiling idea left out:** a PC-side switch "VPS may not start screen capture". Not built; listed under decisions (11).

### 9. Testing without a VPS

- Go: `go test ./...` runs everything in process. `httptest` plus a **virtual authenticator** (the `virtualwebauthn` test library, or a small ES256 software authenticator in the test package if it does not fit) cover enrol, login, sign-counter, expiry and replay. A fake PC client (the Go package `internal/tunnel` run as a client) tests the protocol, proxying, queue and offline rules.
- Run locally: `PCS_TLS_MODE=dev PCS_DOMAIN=localhost PCS_DATA_DIR=<scratch> go run ./cmd/pcserver`. Browsers treat `https://localhost` and `http://localhost` as secure contexts, so passkeys work with Chrome DevTools "WebAuthn" virtual authenticator. The service points at it with `PARENTAL_CONTROL_VPS_URL`-style settings in a scratch data dir (`vps_url=https://localhost:8443`, `PARENTAL_CONTROL_VPS_INSECURE=1` accepts the dev certificate; refused unless the host is `localhost`).
- .NET: `Phase4/*` self-check files, in the existing runner. They run the real tunnel client against the real Go server binary (built by the test into a scratch folder, started with `dev` TLS) when `go` is on the PATH, and skip with a clear line when it is not.
- JS: `node --check` on new files; the VPS pages reuse the design tokens, copied into `server/internal/web/assets/` by a sync script, and a Go test fails if the copies differ from `src/ParentalControl.Service/wwwroot/css/tokens.css` and `base.css`.

### 10. Repo layout

```
server/                      Go module  github.com/darktama/parentalcontrol/server  (go 1.24)
  cmd/pcserver/              main + subcommands: serve, pair, admin-invite, backup, sessions, pc
  internal/config            env parsing
  internal/store             SQLite, migrations (embed *.sql)
  internal/auth              passkeys, sessions, CSRF, enrol tokens
  internal/tunnel            WebSocket server, protocol types, proxying, queue
  internal/devices           link tokens, devices, revoke
  internal/ratelimit
  internal/web               embedded /v/* pages, security headers
  deploy/                    pcserver.service, pcserver.env.example, update.sh, README.md
  scripts/                   build.ps1, sync-assets.ps1
src/ParentalControl.Core/Vps/        pairing client, protocol types, secret store
src/ParentalControl.Service/Tunnel/  TunnelWorker, loopback replay, identity middleware
```

A `server/` module in this repo keeps the protocol types, tests and docs next to the .NET side that speaks it, and one branch ships both. The .NET solution does not build it; `build.ps1` at the repo root is left alone.

## Decisions

Everything here is the user's call. The recommendation is what the plan builds unless told otherwise.

| # | Question | Recommendation |
|---|---|---|
| 1 | Tunnel type | WebSocket from the service (above) |
| 2 | TLS: autocert in the binary, or Caddy in front | autocert. Switch to `proxy` mode only if 443 is shared with other sites. Needs: is anything else on this VPS listening on 80/443? |
| 3 | New phone: active at once with a notice, or held until the admin approves | Active at once with the notice (as the roadmap says). The setting `link_requires_approval` exists, default off |
| 4 | Keep the LAN portal's "Saya:" picker | Keep until project 5; it is the only way for a phone that is not linked, and it works with no VPS |
| 5 | TOTP over the VPS | No. Home network only |
| 6 | Session lengths | 12 h by default, 30 days with "remember", absolute. Device cookies 180 days idle |
| 7 | Max devices per child | 5 |
| 8 | Queue lifetime | 24 h, and an extension ask also dies at midnight |
| 9 | Should the VPS itself notify the parent when a child queues something while the PC is off | No in project 4: it would put a Telegram token on the VPS. Revisit with web push in project 5 |
| 10 | Lock down `C:\ProgramData\ParentalControl` to SYSTEM and Administrators | Yes, in this project (the VPS secret would otherwise be readable by children). Risk: anything that reads the folder as a standard user breaks; the manual checklist covers the Agent and widget |
| 11 | Block screen capture over the tunnel | No: the parent wants it away from home. Telegram notice for new sessions instead |
| 12 | Backups | Local daily 7 copies. Off-box copy is yours to set up (`scp`/`rclone` line documented) |
| 13 | Real domain and VPS facts | `pc.example.com`, Ubuntu LTS, 1 GB are placeholders in docs and the env example. Replace in `/etc/pcserver/pcserver.env` and the PC pairing screen only |
| 14 | Server language, dependencies | Go with `go-webauthn`, `modernc.org/sqlite`, `coder/websocket`, `x/crypto/acme/autocert`, `x/time/rate`. Versions pinned in `go.mod`; the plan's first step checks they resolve |

## Verification

- `go vet ./...`, `go test ./... -race` in `server/`; `dotnet build`, the self-check runner (`Phase4/*`), UI smoke, JS syntax gates as in project 3.
- An end-to-end self-check starts the Go server (dev TLS), pairs a PC, replays portal and admin requests through the tunnel, links a device, revokes it, and runs the offline queue through a disconnect.
- Manual checks need a real phone, the real VPS and a real fingerprint: the plan ends with that checklist.
