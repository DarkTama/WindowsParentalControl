# Project 4: VPS, Passkeys and Phone Linking Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Go server on a VPS that is the single HTTPS front door (passkey login, phone linking, offline queue), reached by the home PC through an outbound WebSocket tunnel.

**Architecture:** `server/` is a Go module (one static binary, SQLite, autocert). The .NET service opens one outbound WebSocket, replays allow-listed requests to its own Kestrel on loopback with a signed-in identity attached, and keeps being the source of truth for rules and UI. The VPS answers only auth, linking, presence and the queue. All protocol shapes are fixed by golden JSON fixtures that both sides test against.

**Tech Stack:** Go 1.24+ (installed here: 1.27.1) with `go-webauthn/webauthn`, `modernc.org/sqlite`, `github.com/coder/websocket`, `golang.org/x/crypto/acme/autocert`, `golang.org/x/time/rate`; .NET 8 (net8.0-windows), SQLite, WPF, plain ES modules, `node` for JS gates.

**Spec:** `docs/superpowers/specs/2026-12-12-project4-vps-passkeys-design.md`. Its "Design" sections are what this plan builds; its "Decisions" recommendations are built as written unless the user changed them.

## Global Constraints

- Branch: `feat/project4-vps-passkeys`, based on `main`. First step of Task 1: `git switch -c feat/project4-vps-passkeys main`, then bring this spec and plan onto it (cherry-pick the `docs: add project 4 spec and plan` commit).
- Commit messages carry **no** `Co-Authored-By` or other attribution lines. Do not push.
- Never touch the installed service or `C:\ProgramData\ParentalControl`. Tests and manual runs set `PARENTAL_CONTROL_DATA_DIR` (.NET) and `PCS_DATA_DIR` (Go) to scratch folders.
- Domain, ports, paths and limits are configuration (`PCS_*` env), never literals in code. `pc.example.com` appears only in docs and `pcserver.env.example`.
- Go gates, run in `server/`: `go vet ./...` and `go test ./... -race -count=1` → exit 0. Cross-build check: `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...`. No cgo anywhere.
- .NET gates: `dotnet build ParentalControl.slnx -c Debug` → 0 errors; `dotnet run --project tests/ParentalControl.Tests -c Debug` → all `✅` lines, exit 0 (`UpdateService CheckForUpdatesAsync` may fail with GitHub "Forbidden": rerun once).
- JS gates for tasks touching `wwwroot` or `server/internal/web`: `for f in $(git ls-files -co --exclude-standard '*.js'); do node --check "$f" || echo "FAIL $f"; done` → no `FAIL`.
- UI gate for XAML tasks: `dotnet run --project tests/ParentalControl.UiSmoke -c Debug -- <empty scratch folder>` → exit 0; open the PNGs of changed screens.
- Existing identifiers, columns and API fields keep their names. Schema and API changes are additive.
- Web strings are keys in both `i18n/id.json` and `i18n/en.json` (VPS pages: both files under `server/internal/web/assets/i18n/`); agent and WPF strings are keys in both `src/Shared/Strings.*.xaml`. Never "grace", "bonus" or "extension". No emoji. Colours from tokens, no `innerHTML`, no browser `alert`/`confirm`, no gradients, controls at least 40 px high (primary 44 px).
- Secrets (tokens, device keys, `pc_secret`, pair codes, cookies, request bodies) are never logged and never returned twice. Everything secret is stored as `SHA-256` hash on the VPS.
- Security values: link token **2 minutes**, single use; enrol token **10 minutes**, single use; pair code **15 minutes**, 5 wrong tries; admin session **12 h**, with remember **30 days** (absolute); device cookie 400 days, idle expiry `PCS_DEVICE_IDLE_DAYS` default **180**; devices per child **5**; link tokens per child **5 per hour**; queue per child **5**, per PC **20**, life **24 h**; tunnel ping **20 s**, dead after **45 s**; max tunnel message **6 MiB**, body **4 MiB**; forwarded request body **1 MiB**; LAN TOTP **5 failures per 5 minutes per IP**.
- Wire protocol version `v: 1`. Tunnel path default `/tunnel`. Cookie names `__Host-pc_admin`, `__Host-pc_device`.
- Tunnel allow-list (both sides): `/`, `/admin`, `/api/admin/`, `/assets/`, `/request`, `/api/request`, `/api/turn`. `/api/agent/` is never forwardable.

## Review Focus

- A LAN client sends `X-PC-Identity` / `X-PC-Tunnel` straight to port 5050 → ignored, still unauthenticated. A request through the tunnel with `role: anon` or `child` to `/api/admin/*` → 401 even when `totp_enabled` is false. Tests in Task 8.
- A child opens `/request?user=<sibling>` or posts `username=<sibling>` through the VPS with their own device cookie → the PC still acts for the linked child. Test in Task 8.
- A link QR is redeemed twice at once, after 2 minutes 1 second, or opened by a link-preview bot (GET only) → exactly one device, others get the same generic failure, the token survives the GET. Tests in Task 5.
- A device is revoked while the PC is off, or while a request with its cookie is in flight → the next request is 401 and the cookie is cleared; the PC learns later. Test in Task 5.
- The tunnel drops between the PC submitting a queued request and acking it → the request is not created twice after reconnect. Tests in Tasks 7 and 8.

## File Map

```
server/go.mod, go.sum, cmd/pcserver/main.go, internal/{config,store,ratelimit,app}/*,
  internal/tunnel/{types.go,testdata/protocol/*.json}, internal/{auth,devices}/doc.go       T1
src/ParentalControl.Core/Vps/*, Core/Data/{DatabaseManager,SettingsRepository}.cs,
  Core/Models/EventType.cs, Service/{Tunnel/*,Web/VpsEndpoints.cs,Web/LinkEndpoints.cs} (stubs),
  tests/ParentalControl.Tests/{Program.cs,Phase4/*.cs (stubs)}                             T2
server/internal/tunnel/{server,proxy,presence,pair}.go, cmd/pcserver/pair.go               T3
server/internal/auth/*, server/internal/web/* (login, enroll, assets), cmd/pcserver/admin.go T4
server/internal/devices/*, server/internal/web/{link,unlinked}.*                           T5
Service/Web/{AdminSessions.cs,WebServerHost.cs (login, CheckAuth only)}, wwwroot/{admin/login.html,js/login.js},
  installer/ParentalControl.iss, Core/Setup/DataDirAcl.cs                                  T6
server/internal/tunnel/queue.go, server/internal/web/offline.*                             T7
Service/Tunnel/*, Service/Web/{VpsEndpoints,WebServerHost,RequestState,TurnEndpoints}.cs   T8
server/deploy/*, server/scripts/*, server/internal/store/backup.go, cmd/pcserver/backup.go T9
Service/Web/LinkEndpoints.cs, Core/Platform/TcpOwner.cs, src/ParentalControl.Agent/*,
  src/Shared/Strings.*.xaml (agent keys), tests/ParentalControl.UiSmoke/*                  T10
src/ParentalControl.Admin/Views/VpsSection.*, Admin/ViewModels/*, Strings (admin keys)     T11
wwwroot/{admin/tabs/settings.js,admin/tabs/home.js,js/request.js,js/components/*,css/*,i18n/*.json} T12
tests/ParentalControl.Tests/Phase4/{EndToEndChecks,GuardChecks4}.cs, README.md, CONTEXT.md,
  docs/superpowers/handoff/*, server/deploy/README.md (checklist)                          T13
```

(Web paths are under `src/ParentalControl.Service/wwwroot/`.)

## Waves

| Wave | Runs in parallel | Why it is safe | Suggested model |
|---|---|---|---|
| 1 | T1, T2 | T1 is only `server/`; T2 is only .NET. Both consume the same golden fixtures that T1 creates, so T2 reads them after T1 merges: T2 may start from the fixtures in this plan's Task 1 and rebase once | Sonnet for both |
| 2 | T3, T4, T5, T6 | T3, T4, T5 own separate Go packages and `internal/web` files (each adds its own pages; shared `web/assets` is created by T4 first, T5 only adds files). T6 is .NET and the only editor of `WebServerHost.cs` login and `CheckAuth` in this wave | Sonnet for all; T5 may use Haiku for its two HTML pages |
| 3 | T7, T8, T9 | T7 Go queue; T8 .NET tunnel and the only `WebServerHost.cs` editor in this wave; T9 deploy files and backup, nothing shared | Sonnet for T7, T8; Haiku for T9 |
| 4 | T10, T11, T12 | T10 Agent and `LinkEndpoints.cs`; T11 WPF Admin project; T12 web only. i18n JSON is shared only by T12 | Sonnet for T10, T12; Haiku for T11 |
| 5 | T13 | Touches the whole tree | Sonnet |

Merge each wave into `feat/project4-vps-passkeys` and rerun the Go and .NET gates before the next.

---

### Task 1: Go module scaffold, config, store, protocol fixtures

**Files:** per the File Map. Create the module `github.com/darktama/parentalcontrol/server`, `go 1.24`.

**Interfaces (produced; Tasks 3, 4, 5, 7, 9 use these):**
- `config.Config` loaded by `config.FromEnv(getenv func(string) string) (Config, error)`: fields `Domain, DataDir, HTTPSAddr, HTTPAddr, TLSMode ("autocert"|"files"|"proxy"|"dev"), TunnelPath, Origin, DeviceIdleDays int, LogLevel`. Defaults: `:443`, `:80`, `autocert`, `/tunnel`, 180, `info`. `Origin` defaults to `https://`+Domain. Missing `PCS_DOMAIN` or `PCS_DATA_DIR` is an error.
- `store.Open(dir string) (*store.DB, error)`: SQLite via `modernc.org/sqlite`, WAL, `busy_timeout=5000`, applies embedded `migrations/NNN_*.sql` in order, records `schema_version`. Migration 001 creates every table named in spec section 6 (`admin_user`, `passkeys`, `admin_sessions`, `enroll_tokens`, `pcs`, `pair_codes`, `children`, `link_tokens`, `devices`, `queue`, `audit`). `store.Hash(s string) string` = hex `SHA-256`. `store.Token(nBytes int) string` = base64url random.
- `ratelimit.New(rate, burst)`, `(*Limiter).Allow(key string) (ok bool, retryAfter time.Duration)`; `ratelimit.Middleware(l *Limiter, key func(*http.Request) string) func(http.Handler) http.Handler`.
- `tunnel/types.go`: Go structs for every message in the spec protocol table (`Hello, Welcome, Req, Res, Call, Reply, Queue, Ack`, `Identity{Role, ChildSid, DeviceID string}`), JSON tags exactly as the fixtures.
- `app.Deps{Cfg, DB, Log *slog.Logger, Tunnel TunnelAPI, Limits}` and the interface
  `TunnelAPI{ Online() bool; Forward(ctx, Req) (Res, error); Call(ctx, op string, args any) (json.RawMessage, error); Notify(ctx, op string, args any) error }`.
  `auth.Register(mux *http.ServeMux, d app.Deps)`, `devices.Register(mux, d)`, `tunnel.Register(mux, d) TunnelAPI` exist as empty functions in their packages (`doc.go` or stub files) so Wave 2 fills them without editing `cmd/pcserver/main.go` or `internal/app`.
- `app.Handler(d Deps) http.Handler` mounts `/healthz` and calls the three `Register` functions, wrapped with the security headers of spec section 3.
- Fixtures in `server/internal/tunnel/testdata/protocol/`: `hello.json, welcome.json, req.json, res.json, call.json, reply.json, queue.json, ack.json`, each one valid message with every field filled (the `req` has `identity: {"role":"child","childSid":"S-1-5-21-1-2-3-1001","deviceId":"d1"}`).

- [ ] **Step 1: Write the failing tests** in `internal/config/config_test.go`, `internal/store/store_test.go`, `internal/tunnel/types_test.go`:

```go
func TestConfigDefaults(t *testing.T)   // PCS_DOMAIN=pc.example.com, PCS_DATA_DIR=/x → HTTPSAddr ":443", TLSMode "autocert", TunnelPath "/tunnel", Origin "https://pc.example.com", DeviceIdleDays 180
func TestConfigRequiresDomainAndDataDir(t *testing.T) // each missing → error naming the variable
func TestOpenMigratesTwiceAndHashesStable(t *testing.T) // Open(dir) twice → schema_version unchanged; Hash("a")=="ca978112…"; Token(32) length 43, unique
func TestFixturesRoundTrip(t *testing.T) // every testdata/protocol/*.json unmarshals into its type and re-marshals to an equal JSON value
func TestLimiterBlocksAfterBurst(t *testing.T) // burst 3 → 4th Allow false with retryAfter > 0; other key unaffected
```

- [ ] **Step 2: Run `go test ./...` in `server/` → FAIL** (packages missing).
- [ ] **Step 3: Implement** the packages and fixtures; `go.mod` gets the five dependencies pinned (`go get` each, then `go mod tidy`; if any module cannot be resolved, stop and report it).
- [ ] **Step 4:** `cmd/pcserver/main.go`: subcommand dispatch (`serve` default, `pair`, `admin-invite`, `backup`, `sessions`, `pc`), each unimplemented one prints "not implemented" and exits 2. `serve` builds `Deps`, TLS per `TLSMode` (`autocert` with cache in `DataDir/certs` and a port-80 redirect/ACME handler; `files`; `proxy` = plain HTTP on `HTTPSAddr`; `dev` = self-signed for `localhost`, in memory), and shuts down on SIGTERM.
- [ ] **Step 5: Gates → PASS** (vet, test -race, cross-build). **Commit** `feat(server): scaffold the Go module, config, store and protocol fixtures`

### Task 2: .NET scaffolding, settings, secret store, pairing client

**Files:** per the File Map.

**Interfaces (produced):**
- `SettingsRepository` keys: `KeyVpsEnabled="vps_enabled"`, `KeyVpsUrl="vps_url"`, `KeyVpsSecret="vps_secret"` (stores the DPAPI blob, base64), `KeyVpsNotifyNewSession="vps_notify_new_session"` (default true), `KeyLinkRequiresApproval="link_requires_approval"` (default false).
- `EventType` adds `VPS_CONNECTED, VPS_DISCONNECTED, DEVICE_LINKED, DEVICE_REVOKED, ADMIN_VPS_SESSION`.
- `DatabaseManager` adds tables `admin_sessions(token_hash TEXT PRIMARY KEY, expires_at TEXT, remember INTEGER, created_at TEXT, via TEXT)` and `applied_queue(seq INTEGER PRIMARY KEY, applied_at TEXT, result TEXT)`.
- `ParentalControl.Core.Vps.VpsSecretStore`: `Save(string secret)`, `string? Load()`, `Clear()` using `ProtectedData` `LocalMachine` scope, base64 in `vps_secret`; `Load()` returns null for a missing or undecryptable value.
- `ParentalControl.Core.Vps.VpsProtocol`: records `Hello, Welcome, Req, Res, Call, Reply, QueueItem, Ack, TunnelIdentity` with `System.Text.Json` names equal to the fixtures; `VpsProtocol.Allowed(string path)` → true only for the allow-list in Global Constraints (prefix match on `/`-boundaries; `/api/agent/x` and `/admin/../api/agent/x` false).
- `VpsPairing.PairAsync(HttpClient http, string baseUrl, string code, string pcName, CancellationToken ct)` → `PairResult(bool Ok, string? Error)`; on success saves url and secret and sets `vps_enabled=true`. `VpsPairing.Disconnect()` clears secret, sets `vps_enabled=false`. Rejects non-`https` URLs unless host is `localhost` (and, for `localhost`, accepts any certificate only when env `PARENTAL_CONTROL_VPS_INSECURE=1`).
- Stubs, empty, wired from `WebServerHost` and `Program.cs`: `Service/Tunnel/TunnelWorker.cs` (hosted service), `Web/VpsEndpoints.cs` (`app.MapVpsEndpoints(checkAuth, ...)`), `Web/LinkEndpoints.cs` (`app.MapLinkEndpoints(...)`). Test classes in `ParentalControl.Tests.Phase4`: `VpsCoreChecks, TunnelChecks, IdentityChecks, AdminSessionChecks, LinkChecks, QueueApplyChecks, EndToEndChecks, GuardChecks4`, each `static void Run()`, called from `Program.cs` after the Phase3 checks.

- [ ] **Step 1: Write the failing test** in `Phase4/VpsCoreChecks.cs`:

```csharp
Debug.Assert(VpsProtocol.Allowed("/api/admin/grant") && VpsProtocol.Allowed("/request") && VpsProtocol.Allowed("/assets/js/a.js"), "Allow-list");
Debug.Assert(!VpsProtocol.Allowed("/api/agent/status") && !VpsProtocol.Allowed("/api/administrator") && !VpsProtocol.Allowed("/admin/../api/agent/status") && !VpsProtocol.Allowed("//api/agent/x"), "Not forwardable");
VpsSecretStore.Save("s3cret"); Debug.Assert(VpsSecretStore.Load() == "s3cret" && !SettingsRepository.Get(SettingsRepository.KeyVpsSecret, "").Contains("s3cret"), "Stored protected");
VpsSecretStore.Clear(); Debug.Assert(VpsSecretStore.Load() is null, "Cleared");
foreach (var f in Directory.GetFiles(FixtureDir(), "*.json")) VpsProtocol.ParseByName(Path.GetFileNameWithoutExtension(f), File.ReadAllText(f)); // every Go fixture parses
Console.WriteLine("✅ VPS Core Passed.");
```

- [ ] **Step 2: Run → compile failure.**
- [ ] **Step 3: Implement** the Core types, settings, tables and stubs. `PairAsync` posts `{code, name}` to `<url>/api/pc/pair` and expects `{pcId, secret}`; fixture-test it against a local `HttpListener` fake.
- [ ] **Step 4: Gates → PASS.** **Commit** `feat(core): add VPS settings, secret store, protocol types and pairing client`

### Task 3: Tunnel server, proxying and pairing (Go)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 1 `TunnelAPI`, `Deps`, `types.go`, `store`.
- Produces: `tunnel.Register` mounts `GET <TunnelPath>` (WebSocket; bearer = pc_secret, compared by `store.Hash`), `POST /api/pc/pair` and `POST /api/pc/enroll` (bearer; returns `{url}` for the passkey enrolment link; implemented in Task 4 via `auth.NewEnrolToken`, this task defines the route and calls the hook `var EnrolHook func(ctx) (string, error)` that Task 4 sets). `pcserver pair [--name N] [--replace]` prints the code. `Forward` serialises a `Req` with a fresh id, waits for `Res` up to 25 s (504 `pc_timeout`), enforces the 4 MiB body cap. `Call`/`Notify` for RPC. Presence: `Online()` true only while a tunnel is live and a pong came within 45 s. A second connection closes the first with code 4000. The tunnel keeps `children` from `hello` in the `children` table.
- The proxy handler (`proxy.go`) is mounted as the catch-all `/` fallback by `tunnel.Register`: applies the allow-list (404 otherwise), the route decision table of spec "What each side answers" (consults `auth.Identify(r)` and `devices` through the `app.Identifier` interface defined in Task 1's `app` package as `Identify(r *http.Request) tunnel.Identity` with a default of `anon`), strips `Cookie`, `Authorization` and every `X-PC-*` from the forwarded request, enforces 1 MiB request and 4 MiB response limits, and requires the CSRF Origin check on unsafe methods (`auth.CheckOrigin(r) bool`, a function var defaulting to "same host").

- [ ] **Step 1: Write the failing tests** in `internal/tunnel/tunnel_test.go` (fake PC = `coder/websocket` client in the test):

```go
func TestPairCodeSingleUseAndFiveWrongTries(t *testing.T)    // right code once → secret returned once; reuse → 403; 5 wrong tries kill a fresh code
func TestTunnelRejectsBadSecret(t *testing.T)                // wrong bearer → 401, no upgrade
func TestForwardRoundTripAndHeaderStripping(t *testing.T)    // GET /api/admin/dashboard with a Cookie → PC sees no Cookie/Authorization/X-PC-*; res headers allow-listed only
func TestAgentPathNeverForwarded(t *testing.T)               // /api/agent/status, /api/administrator, /api/admin/../agent/x → 404, PC receives nothing
func TestSecondConnectionReplacesFirst(t *testing.T)         // first conn closed with code 4000, Online() stays true
func TestDeadPeerMarksOffline(t *testing.T)                  // peer stops ponging (clock injected) → Online() false within 45 s
func TestOversizeBodyRefused(t *testing.T)                   // 1 MiB+1 request → 413; PC response of 4 MiB+1 → 502
func TestPCTimeout(t *testing.T)                             // no res in the (injected) timeout → 504 with code pc_timeout
```

- [ ] **Step 2: Run → FAIL.**
- [ ] **Step 3: Implement** `server.go` (accept, hello/welcome, read loop, ping), `proxy.go`, `presence.go`, `pair.go` and the CLI; correlation map `id → chan Res`, cleaned on timeout and on disconnect (pending calls fail with `pc_offline`).
- [ ] **Step 4: Gates → PASS.** **Commit** `feat(server): tunnel endpoint, request proxy and PC pairing`

### Task 4: Passkeys, sessions, CSRF and login pages (Go)

**Files:** per the File Map. `server/internal/web/assets/` gets `css/tokens.css`, `css/base.css` (copied by `scripts/sync-assets.ps1` from the PC wwwroot, see Task 9 for the script; copy once by hand here) and the shared `js/webauthn.js`.

**Interfaces:**
- Consumes: Task 1 `Deps`, `store`, `ratelimit`.
- Produces:
  - `auth.Register(mux, d)` mounts `POST /auth/login/begin`, `POST /auth/login/finish` (`{credential, remember bool}`), `POST /auth/logout`, `GET /auth/session` (`{signedIn bool}`), `POST /auth/enroll/begin`, `POST /auth/enroll/finish` (both need `{token}` from the fragment page), `GET /enroll`, `GET /v/login.html`, `/v/assets/*`.
  - `auth.Identify(r) (admin bool, sessionID string)`; middleware `auth.RequireAdmin`; `auth.CheckOrigin(r) bool` (Origin equals `cfg.Origin`, else `Sec-Fetch-Site: same-origin`, else false; used by Task 3's proxy).
  - `auth.NewEnrolToken(ctx, db) (rawToken string, err error)` (20 random bytes, 10 minutes, hashed) and `auth.EnrolURL(cfg, tok)` = `<origin>/enroll#<tok>`; sets `tunnel.EnrolHook`.
  - RPC handlers registered on `Deps.Tunnel`: `passkeys.list`, `passkeys.remove` (refuses removing the last passkey), `enroll.create`.
  - Cookies `__Host-pc_admin` per spec section 3; `pcserver admin-invite` prints `EnrolURL`; `pcserver sessions revoke --all`.
  - Removing a passkey deletes all sessions.

- [ ] **Step 1: Write the failing tests** in `internal/auth/auth_test.go` with a virtual authenticator (`virtualwebauthn`, or a small ES256 software authenticator in `internal/auth/authtest/` if the library does not fit):

```go
func TestEnrolTokenSingleUseAndExpires(t *testing.T)         // 10 min + 1 s later → fail; second use → fail; both with the same generic error
func TestFirstPasskeyEnrolThenLogin(t *testing.T)            // enrol with token, login/begin+finish → Set-Cookie __Host-pc_admin: Secure, HttpOnly, SameSite=Strict, Path=/, no Domain
func TestRememberLifetime(t *testing.T)                      // remember=false → expires in 12 h; true → 30 days, absolute (a later use does not extend it)
func TestChallengeSingleUseAndExpiry(t *testing.T)           // replayed finish → 400; challenge older than 5 minutes → 400
func TestSignCounterRegressionRejected(t *testing.T)         // counter going backwards → 401 and an audit row
func TestRemovingLastPasskeyRefused(t *testing.T)
func TestRemovingPasskeyRevokesSessions(t *testing.T)
func TestPostWithoutMatchingOriginIs403(t *testing.T)        // POST /auth/logout with Origin https://evil.test → 403; no Origin but Sec-Fetch-Site: same-origin → ok
func TestAuthRateLimit(t *testing.T)                         // 11th /auth/login/begin in a minute from one IP → 429 with Retry-After
func TestSecurityHeadersPresent(t *testing.T)                // HSTS, CSP default-src 'self', nosniff, no-referrer, DENY on /v/login.html
```

- [ ] **Step 2: Run → FAIL.**
- [ ] **Step 3: Implement** with `go-webauthn/webauthn` (discoverable, UV required, attestation none); store challenges in a mutex-guarded map with expiry. Pages `login.html`, `enroll.html` use modules, no inline script; strings in both i18n files under `login.*` and `enroll.*` (Indonesian default).
- [ ] **Step 4: Gates → PASS** (Go and `node --check`). **Commit** `feat(server): passkey login, sessions, enrolment and CSRF origin check`

### Task 5: Phone linking and devices (Go)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 1 `Deps`, `TunnelAPI`; Task 4 `auth.CheckOrigin`, `RequireAdmin` (use through `app.Deps` hooks so this task compiles with Task 4 stubbed: a `RequireAdmin func(http.Handler) http.Handler` field on `Deps`, set by `auth.Register`).
- Produces:
  - RPC handlers on the tunnel: `link.create {childSid, childName}` → `{url, expiresAt}`; `devices.list {}` → `[{id, childSid, childName, name, createdAt, lastSeenAt, revoked}]`; `devices.revoke {id}`.
  - `GET /link` (page), `POST /api/vps/link/redeem {token, deviceName}` → sets `__Host-pc_device`, notifies the PC with `device.linked {childSid, childName, deviceId, deviceName}`; `GET /v/unlinked.html`; admin-session routes `GET /api/vps/devices` and `POST /api/vps/devices/revoke` (work with the PC off; need `RequireAdmin` and the Origin check).
  - `devices.Identify(r) (childSid, deviceID string, ok bool)`: validates the cookie hash, rejects revoked and idle-expired devices, clears the cookie on rejection, updates `last_seen_at`. Registered as the child half of `app.Identifier`.
  - Cap: 5 active devices per child; 5 link tokens per child per hour; when `link.create` carries `requireApproval: true` (the PC sends its `link_requires_approval` setting), the new device is `pending` and `Identify` rejects it until RPC `devices.approve {id}`.

- [ ] **Step 1: Write the failing tests** in `internal/devices/devices_test.go`:

```go
func TestRedeemOnceOnlyUnderRace(t *testing.T)               // 20 goroutines POST the same token → exactly one 200, 19 generic failures; one devices row
func TestRedeemExpiresAtTwoMinutes(t *testing.T)             // 2:00 + 1 s (injected clock) → generic failure
func TestOpeningLinkPageDoesNotConsumeToken(t *testing.T)    // GET /link and GET /link#tok (a preview bot) → token still redeemable
func TestNewTokenReplacesOlderOpenToken(t *testing.T)
func TestSixthDeviceRefused(t *testing.T)                    // child with 5 active → 409 with a code the page translates
func TestRevokeWorksWithPCOffline(t *testing.T)              // tunnel Online()=false; revoke → next request with the cookie → 401 and Set-Cookie clears it
func TestRevokedCookieInFlight(t *testing.T)                 // Identify before and after revoke in one test → ok then not ok
func TestIdleDeviceExpires(t *testing.T)                     // 181 days idle (injected clock) → rejected
func TestDeviceKeyStoredHashedOnly(t *testing.T)             // raw cookie value appears nowhere in the sqlite file bytes
func TestRedeemRateLimit(t *testing.T)                       // 6th redeem in 10 minutes from one IP → 429
func TestLinkNotifiesPC(t *testing.T)                        // fake tunnel records Notify("device.linked", {...}) with the child's name and device name
```

- [ ] **Step 2: Run → FAIL.**
- [ ] **Step 3: Implement.** Token = `store.Token(20)` base32-safe; consume with one `UPDATE … WHERE used_at IS NULL AND expires_at > ?` and check `RowsAffected`. `link.html` reads `location.hash`, shows the child name only after a `POST /api/vps/link/peek` that does **not** consume (returns name, device-name suggestion and 404 for bad tokens); redeem happens on the button. Keys under `link.*` and `unlinked.*` in both i18n files.
- [ ] **Step 4: Gates → PASS.** **Commit** `feat(server): link a phone by QR token, device list and revoke`

### Task 6: LAN admin sessions in the database, remember device, TOTP rate limit, data folder ACL (.NET)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 2 `admin_sessions` table.
- Produces:
  - `AdminSessions` (Service/Web): `string Create(bool remember, string via)` → raw token; `bool IsValid(string token)`; `void Delete(string token)`; `void DeleteAll()`. Stores `SHA-256` hex; 12 h, or 30 days when remember; expired rows are pruned at startup and on create. `WebServerHost` login uses it instead of `_validAdminTokens`; the cookie keeps its name `pc_admin_session` and flags (`HttpOnly`, `SameSite=Strict`), and gets `Expires` = the real expiry.
  - `LoginThrottle.TryAcquire(string ip)` / `RecordFailure(string ip)`: 5 failures per 5 minutes per IP, then `429` on `/api/admin/login`.
  - Login page checkbox `Ingat perangkat ini (30 hari)` sent as form field `remember=1`; keys `login.remember` in both i18n files.
  - `DataDirAcl.Apply(string dir)`: sets the folder to SYSTEM and Administrators full control, no inheritance from `Users`; a no-op when `PARENTAL_CONTROL_DATA_DIR` is set. Called at service start and by the installer after file copy (`icacls` line).

- [ ] **Step 1: Write the failing test** in `Phase4/AdminSessionChecks.cs`:

```csharp
var t1 = AdminSessions.Create(remember: false, via: "lan");
Debug.Assert(AdminSessions.IsValid(t1), "Fresh session valid");
AdminSessions.ReloadFromDatabaseForTest();
Debug.Assert(AdminSessions.IsValid(t1), "Survives a service restart");
var t2 = AdminSessions.Create(true, "lan");
Debug.Assert(AdminSessions.ExpiresAt(t2) - DateTime.UtcNow > TimeSpan.FromDays(29) && AdminSessions.ExpiresAt(t1) - DateTime.UtcNow < TimeSpan.FromHours(13), "Remember is 30 days, default 12 h");
AdminSessions.ExpireForTest(t1); Debug.Assert(!AdminSessions.IsValid(t1), "Expired");
Debug.Assert(!AdminSessions.RawTokenInDatabase(t2), "Only the hash is stored");
for (int i = 0; i < 5; i++) LoginThrottle.RecordFailure("10.0.0.9");
Debug.Assert(!LoginThrottle.TryAcquire("10.0.0.9") && LoginThrottle.TryAcquire("10.0.0.10"), "Throttle per IP");
Console.WriteLine("✅ Admin Sessions Passed.");
```

- [ ] **Step 2: Run → compile failure.**
- [ ] **Step 3: Implement** the three classes and edit `WebServerHost.cs` login, logout, `CheckAuth`, `IsAdminAuthenticated` only. Keep the "TOTP off → open" rule for **direct LAN** requests (unchanged behaviour); Task 8 adds the tunnel rule in front.
- [ ] **Step 4:** Edit `installer/ParentalControl.iss` to call `icacls` after install; do not run the installer. Add a guard test that the `.iss` contains the `icacls` call for `{commonappdata}\ParentalControl`.
- [ ] **Step 5: Gates → PASS** (build, tests, JS syntax). **Commit** `feat(web): keep admin sessions in the database, remember device, throttle logins, lock the data folder`

### Task 7: Offline queue and the "PC sedang mati" page (Go)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 3 `TunnelAPI`, presence callbacks; Task 5 `devices.Identify`; Task 4 `RequireAdmin`.
- Produces:
  - `queue.Enqueue(ctx, childSid, kind string, payload json.RawMessage) (seq int64, err error)` with the rules of spec section 5 (errors: `queue.pending`, `queue.full`); wired into `POST /api/request` when the PC is offline and the identity is a child device (answer `202 {queued:true, seq}`), and `GET /api/request/state` offline → `{pcOffline:true, queued:[{kind, minutes, createdAt, status, code}]}`; turn routes offline → 503 `{code:"turn.pc_off"}`.
  - On tunnel connect (`OnConnect` hook from Task 3), deliver `queue` frames in `seq` order, one at a time, waiting for `ack`; `applied` or `dropped` updates the row; items past 24 h or whose device is revoked are dropped with `queue.expired` / `queue.revoked` before delivery; extension asks created on an earlier local date are dropped with `queue.stale_day` (local date = `PCS_TZ`, default `Local`).
  - `GET /v/offline.html` (admin session required; HTML shell) fed by `GET /api/vps/offline` → `{queuedByChild, devices, passkeys}`; the proxy serves it for `/admin` when the PC is off.

- [ ] **Step 1: Write the failing tests** in `internal/tunnel/queue_test.go` (fake PC client):

```go
func TestQueueOnePerChildPerKind(t *testing.T)               // second extension ask → queue.pending; a schedule ask is allowed
func TestQueueCaps(t *testing.T)                             // 6th item for one child → queue.full; 21st overall → queue.full
func TestDeliveredInOrderOneAtATime(t *testing.T)            // 3 items: next frame only after the previous ack
func TestNothingIsGrantedOnlyQueued(t *testing.T)            // fake PC receives kind "request" payloads only; the server sends no admin or grant op
func TestExpiredAndStaleDayAndRevokedDropped(t *testing.T)   // 24 h + 1 s; extension from yesterday; revoked device → dropped with the three codes
func TestReconnectMidApplyDoesNotDuplicate(t *testing.T)     // conn dies after the PC got seq 7 but before ack; reconnect → seq 7 resent with the same seq, and the fake PC's applied set shows one create
func TestOfflineStateAndTurnRefusal(t *testing.T)            // GET state → pcOffline true; POST /api/turn → 503 turn.pc_off
func TestAdminPageWhenPCOffIsOfflineShell(t *testing.T)      // GET /admin with admin session and tunnel down → offline page, not 502
```

- [ ] **Step 2: Run → FAIL.**
- [ ] **Step 3: Implement** `queue.go` (SQLite-backed, status transitions in one transaction each) and the offline page (`offline.html`, `offline.js`, keys `offline.*` in both i18n files; revoke buttons call Task 5's routes).
- [ ] **Step 4: Gates → PASS.** **Commit** `feat(server): queue child requests while the PC is off`

### Task 8: Tunnel client, identity middleware and admin facade (.NET)

**Files:** per the File Map. This task is the only editor of `WebServerHost.cs`, `RequestState.cs` and `TurnEndpoints.cs` in its wave.

**Interfaces:**
- Consumes: Task 2 `VpsProtocol`, `VpsSecretStore`, settings; Task 6 `AdminSessions` (unchanged).
- Produces:
  - `TunnelWorker`: connects to `wss://<host of vps_url>` + tunnel path (`/tunnel`, overridable by setting `vps_tunnel_path`) with the bearer secret; sends `hello` (children from `UserRepository`, resent when they change); reconnect backoff 1→60 s jittered; reloads settings every 10 s; logs `VPS_CONNECTED/VPS_DISCONNECTED` events once per transition. Replays each `req` that passes `VpsProtocol.Allowed` to `http://127.0.0.1:<port>` with `X-PC-Tunnel` and `X-PC-Identity`, 25 s timeout, returns `res` (body ≤ 4 MiB else a 502 `res`).
  - `TunnelGate` (middleware, registered first): `X-PC-Tunnel` / `X-PC-Identity` honoured only when the request is loopback **and** the secret (random per process, `TunnelGate.Secret`) matches; otherwise both headers are removed. Exposes `ctx.TunnelIdentity()` → `TunnelIdentity?`.
  - `CheckAuth(ctx)`: tunnelled → true only for role `admin`, ignoring `totp_enabled`; not tunnelled → Task 6 behaviour.
  - `RequestState.ResolveRequestUser`: tunnelled `child` → that child (SID lookup), `IsAdminTesting=false`, `fromThisPc=false`; tunnelled `admin` → admin-testing as today; tunnelled `anon` → no user. `/api/request` and `/api/turn*` overwrite body `username` and `?user=` with the linked child.
  - `/api/agent/*` returns 403 for any tunnelled request.
  - RPC handling (VPS→PC `call`): `device.linked` → event `DEVICE_LINKED`, Telegram message and a `pending_telegram_queue` entry when offline, Beranda strip data in `GET /api/admin/dashboard` (`newDevices`); `device.revoked` → event; `admin.session.started` → event `ADMIN_VPS_SESSION` and Telegram when `vps_notify_new_session`. Queue `queue` frames → submit through the same function `POST /api/request` uses, check/record `applied_queue` by `seq` first, then `ack`.
  - Admin facade in `VpsEndpoints.cs` (all behind `CheckAuth`): `GET /api/admin/devices`, `POST /api/admin/devices/revoke {id}`, `GET /api/admin/passkeys`, `POST /api/admin/passkeys/remove {id}`, `POST /api/admin/passkeys/enroll` → `{url}` (each via tunnel RPC; 503 `{code:"vps.offline"}` when not connected), `GET /api/admin/vps/status` → `{enabled, connected, url}`.

- [ ] **Step 1: Write the failing tests** in `Phase4/IdentityChecks.cs`, `TunnelChecks.cs`, `QueueApplyChecks.cs` (the tunnel is tested against an in-test `HttpListener` WebSocket fake; the real Go server is exercised in Task 13):

```csharp
// IdentityChecks: the service host runs on a scratch port with TOTP disabled
Debug.Assert(await Get("/api/admin/dashboard", lanHeaders: ("X-PC-Identity", Admin)).Status == 200, "Direct LAN: TOTP off stays open, unchanged");
Debug.Assert(await GetViaGate("/api/admin/dashboard", "X-PC-Identity", Admin, secret: "wrong") is { Status: 200 } && !HeaderSeenByHandler("X-PC-Identity"), "Wrong secret: header stripped");
Debug.Assert((await Tunnelled("/api/admin/dashboard", Anon)).Status == 401, "anon is refused although TOTP is off");
Debug.Assert((await Tunnelled("/api/admin/dashboard", Child("S-1-5-21-1-2-3-1001"))).Status == 401, "child is refused on admin");
Debug.Assert((await Tunnelled("/api/admin/dashboard", Admin)).Status == 200, "admin identity accepted");
Debug.Assert((await Tunnelled("/api/agent/status", Admin)).Status == 403, "agent API never via tunnel");
var st = await Tunnelled("/api/request/state?user=Sibling", Child(kakakSid));
Debug.Assert(JsonUser(st) == "Kakak", "?user= ignored for a linked child");
var post = await Tunnelled("/api/request", Child(kakakSid), body: """{"requestType":"extension","minutes":15,"reason":"x","username":"Adik"}""");
Debug.Assert(RequestOwner(post) == "Kakak", "Body username overwritten");
// TunnelChecks
Debug.Assert(ReplayRes("/api/agent/status").Status == 404 && !KestrelSawRequest, "Not allow-listed: answered 404 without calling Kestrel");
Debug.Assert(Backoff(1) is >= 1000 and <= 2000 && Backoff(20) <= 60000, "Backoff bounded");
// QueueApplyChecks
Debug.Assert(Apply(queueItem(seq: 7)) == "applied" && Apply(queueItem(seq: 7)) == "applied" && GraceRequestCount(kakak) == 1, "Same seq twice creates one request");
Debug.Assert(Apply(queueItem(seq: 8, minutes: 9999)) == "dropped", "Validation refusal is dropped with the PC's code");
Console.WriteLine("✅ Tunnel Identity Passed.");
```

- [ ] **Step 2: Run → FAIL.**
- [ ] **Step 3: Implement** the worker, gate and edits. Pass `X-PC-Identity` as base64 JSON; reject a malformed one as anon.
- [ ] **Step 4: Gates → PASS** (build, tests, `Web API Routes` check updated to read the new files). **Commit** `feat(service): outbound tunnel to the VPS with identity, queue apply and admin facade`

### Task 9: Deployment files, backups, asset sync (Go and docs)

**Files:** per the File Map.

**Interfaces:**
- Produces: `store.Backup(db *DB, dir string, keep int) (string, error)` (`VACUUM INTO` `pcserver-YYYYMMDD.db`, prunes beyond `keep`); a daily goroutine at 03:10 (`PCS_BACKUP_KEEP` default 7); `pcserver backup --out file`; `deploy/pcserver.service` (spec section 7 hardening list), `deploy/pcserver.env.example` (all `PCS_*`, placeholder `pc.example.com`), `deploy/update.sh` (backup, move into place, restart, `curl /healthz`, rollback to `pcserver.prev`), `deploy/README.md` (first install: user, dirs, `ufw`, DNS, `pair`, `admin-invite`; hardening; logs; restore; off-box `rclone` example), `scripts/build.ps1` (cross-compile, writes `server/dist/pcserver` with the version), `scripts/sync-assets.ps1` (copies `tokens.css`, `base.css` from the PC wwwroot).

- [ ] **Step 1: Write the failing tests:**

```go
func TestBackupKeepsSevenAndIsReadable(t *testing.T)   // 9 backups created with injected dates → 7 files; the newest opens and has the same schema_version
func TestAssetCopiesMatchPCSource(t *testing.T)        // internal/web/assets/css/{tokens,base}.css bytes equal ../../src/ParentalControl.Service/wwwroot/css/*
func TestEnvExampleListsEveryVariable(t *testing.T)    // every PCS_* the config package reads appears in deploy/pcserver.env.example
func TestUnitFileHardening(t *testing.T)               // service file contains NoNewPrivileges=true, ProtectSystem=strict, CAP_NET_BIND_SERVICE, MemoryMax=300M, User=pcserver
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement** the Go parts and write the files. **Step 4: Gates → PASS**, and `pwsh server/scripts/build.ps1` produces a Linux binary under 25 MB.
- [ ] **Step 5: Commit** `feat(server): deployment files, daily backup and asset sync`

### Task 10: Agent "Hubungkan HP" and the link endpoints (.NET + WPF)

**Skills:** `ui-ux-pro-max`, `emil-design-eng`.

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 8 `TunnelWorker.Call(op, args)`; Task 2 QRCoder in Core.
- Produces:
  - `TcpOwner.GetSessionAndSid(IPEndPoint remote)` → `(int sessionId, string sid)?` using `GetExtendedTcpTable` (client port → PID → `ProcessIdToSessionId` → the session's user SID via `SessionManager`).
  - `POST /api/agent/link/start` (loopback; caller identity from `TcpOwner`; restricted users only; refuses when `vps.offline` or the child already has 5 devices) → `{url, expiresAt}`; `GET /api/agent/link/status` → `{state: "waiting"|"linked"|"expired", deviceName?}` driven by the `device.linked` call.
  - `LinkWindow` in the Agent: QR (QRCoder, quiet zone, 280 px), "Menunggu HP…", visible 2:00 countdown, regenerate on expiry, "Terhubung: {device}" on success; reachable from the tray menu and the widget menu "Hubungkan HP". Keys `agent.link.*` in `Strings.id.xaml` and `Strings.en.xaml`; Win32 popups unchanged.
  - The menu item is hidden when the service reports `vps.connected = false` in `GET /api/agent/status` (additive field `vpsConnected`).

- [ ] **Step 1: Write the failing tests** in `Phase4/LinkChecks.cs`:

```csharp
Debug.Assert(TcpOwner.GetSessionAndSid(ownLoopbackClientEndpoint) is { } o && o.sessionId == Process.GetCurrentProcess().SessionId, "Caller resolved from the TCP owner");
Debug.Assert(await LinkStartAs(kakakSid, bodyUsername: "Adik") is { Child: "Kakak" }, "Body username is ignored");
Debug.Assert((await LinkStartAs(adminSid)).Status == 403, "Administrators do not link phones");
Debug.Assert((await LinkStart(vpsOffline)).Code == "vps.offline", "Needs the tunnel");
Debug.Assert(LinkStatusAfterDeviceLinked(kakak).State == "linked" && LinkStatusAfterWait(kakak, minutes: 3).State == "expired", "Status follows the VPS call and the 2 minutes");
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4:** Add the window to `tests/ParentalControl.UiSmoke` and open its PNG; check the QR is scannable by decoding it back with QRCoder's data. **Step 5: Gates → PASS. Commit** `feat(agent): link a phone with a QR code`

### Task 11: WPF setup app: "Hubungkan VPS" (.NET)

**Skills:** `ui-ux-pro-max`.

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 2 `VpsPairing`, `VpsSecretStore`.
- Produces: `VpsSection` user control on the status page (and one optional line under step 3 of the wizard): fields address and pairing code, "Hubungkan" (calls `PairAsync`), state line (not paired / paired, service connected or not, read from `vps_enabled` and the last `VPS_CONNECTED` event), "Putuskan" (confirm, then `Disconnect`), "Buat tautan passkey" (POST `<url>/api/pc/enroll` with the secret, shows the URL and a QR with a 10-minute countdown). "Buka dashboard web" uses the VPS URL when enabled, else the LAN URL (`WebAddress`). Keys `admin.vps.*` in both Strings files; errors are translated, never raw exceptions.

- [ ] **Step 1: Write the failing test** in `Phase4/VpsCoreChecks.cs`: `VpsSection`'s view model `VpsSectionModel` given a fake pairing client: bad code → message key `admin.vps.err_code`, no settings change; good code → `vps_enabled` true; `Disconnect` → secret cleared and `vps_enabled` false; `OpenUrl()` returns the VPS URL when enabled and the LAN URL otherwise.
- [ ] **Step 2: Run → FAIL.** **Step 3: Implement** view model first, then XAML. **Step 4: UI smoke → PNG opened and checked at 125% scale; gates PASS. Commit** `feat(admin): pair the PC with the VPS from the setup app`

### Task 12: Web: devices, passkeys, notices and the portal on the VPS

**Skills:** `ui-ux-pro-max`, `mobile-native`, `break-ui`.

**Files:** per the File Map (web paths under `src/ParentalControl.Service/wwwroot/`).

**Interfaces:**
- Consumes: Task 8 admin facade routes and `GET /api/request/state` extra fields (`pcOffline`, `queued`, `viaVps`) that the service passes through from the VPS answer or sets when the identity is a linked child.
- Produces:
  - Pengaturan, section "Perangkat": per child a list (device name, linked date, last seen, `Cabut` through a bottom sheet confirmation, no `confirm()`); "Passkey" section: list, `Tambah passkey` (shows the returned URL as link and QR drawn client-side with the existing component helper or a copy button if no QR helper exists), remove; both show an inline "Tidak terhubung ke VPS" state on 503 `vps.offline`. Section hidden when `GET /api/admin/vps/status` says `enabled:false`.
  - Beranda: a dismissible strip "HP baru terhubung ke akun {child}" from `dashboard.newDevices`.
  - `request.js`: when `viaVps` is true there is no "Saya:" chip, the header shows the child's name; when `pcOffline` the page shows "PC sedang mati" with the queued asks and their state (`queued`, `applied`, `dropped` + `error.<code>`), the turn tab disabled; a submit that returns `202 {queued:true}` shows "Dikirim saat PC menyala". LAN behaviour unchanged.
  - i18n: `admin.devices.*`, `admin.passkeys.*`, `admin.home.new_device`, `request.offline.*`, `error.queue.*`, `error.turn.pc_off` in both files.

- [ ] **Step 1: Write the failing test** by extending the guard in `Phase4/GuardChecks4.cs` (finished in Task 13) with: i18n parity for every new key, no `innerHTML`/`confirm(`/`alert(` in changed files, and a `node` test `tests/web/portal-offline.test.mjs` for the pure function `portalMode(state)` in `js/request-mode.js` → `'lan-picker' | 'linked' | 'offline' | 'unlinked'`, covering: no `viaVps` and several children → `lan-picker`; `viaVps` → `linked`; `pcOffline` wins over `viaVps`; missing fields → `lan-picker`.
- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS** (JS syntax, parity, `node tests/web/*.mjs`). Check at 390 px width with the worst-case data of `break-ui` (child name 40 characters, device name 60 characters, 5 devices, 0 devices). **Commit** `feat(web): list devices and passkeys, show linked and offline states`

### Task 13: End-to-end check, guards, docs and the user's checklist

**Files:** per the File Map.

- [ ] **Step 1: Write `Phase4/EndToEndChecks.cs`:** when `go` is on the PATH, build `server/` into a scratch folder, start it with `PCS_TLS_MODE=dev`, `PCS_DOMAIN=localhost`, a scratch `PCS_DATA_DIR`, then in one scratch `PARENTAL_CONTROL_DATA_DIR` service host: pair with a code from `pcserver pair`, wait for connected, then assert:

```csharp
Debug.Assert((await VpsGet("/request")).Status == 200 && (await VpsGet("/request")).Body.Contains("unlinked") , "No identity: the unlinked page");
var link = await StartLinkAs(kakak);            // Agent API
await Redeem(link.Url, "Pixel test");           // plays the phone
Debug.Assert((await PhoneGet("/api/request/state")).Json.Username == "Kakak", "Linked phone is Kakak");
Debug.Assert((await PhoneGet("/api/request/state?user=Adik")).Json.Username == "Kakak", "Sibling impersonation fails");
Debug.Assert(EventsContain("DEVICE_LINKED"), "PC was told");
await Revoke(deviceId); Debug.Assert((await PhoneGet("/api/request/state")).Status == 401, "Revoked");
StopTunnel(); var q = await PhoneGet("/api/request/state"); Debug.Assert(q.Json.PcOffline, "Offline state");
// (after re-linking) queue one ask while off, restart tunnel
Debug.Assert(GraceRequestCount(kakak) == 1 && QueuedStatus() == "applied", "Queued ask applied once on reconnect");
```

  The test prints "skipped: go not found" and passes when `go` is missing.
- [ ] **Step 2: Write `Phase4/GuardChecks4.cs`:** the allow-list in `VpsProtocol.cs` equals the one in `server/internal/tunnel/proxy.go` (parse both, compare); `server/` contains no `pc.example.com` outside `deploy/` and tests; no `Cookie`/`Authorization` forwarded (grep the proxy file for the strip list); no literal `5050` or `/tunnel` outside config defaults and tests; Task 12 guards.
- [ ] **Step 3: Update `README.md`** (VPS mode, what the VPS can and cannot do, linking, the offline queue, LAN fallback) and `CONTEXT.md` (**VPS**, **Tunnel**, **Passkey**, **Device Key**, **Link Token**, **Offline Queue**). Update `docs/superpowers/handoff/2026-12-10-project2-status.md` project 4 row and add a "Project 4 — cek manual" section copied from the checklist below.
- [ ] **Step 4: All gates (Go and .NET) → PASS. Commit** `test: guard project 4 rules, document the VPS`
- [ ] **Step 5: Hand the manual checklist to the user.** Do not tick it.

---

## Manual checklist for the user

Needs your VPS and domain, the PC with the new build (stop the installed service, or run the build in console mode with a scratch `PARENTAL_CONTROL_DATA_DIR`), a phone with a fingerprint sensor, a second phone as a "child" phone, and the Telegram bot. Replace `pc.example.com` below with your domain.

**Deploy the VPS** (details in `server/deploy/README.md`)
- [ ] V1. DNS: an A record for your domain points at the VPS. On the VPS: `sudo ufw allow 22,80,443/tcp`; port 80 and 443 are free (`ss -ltnp`). If not, set `PCS_TLS_MODE=proxy` and use Caddy.
- [ ] V2. On this PC: `pwsh server/scripts/build.ps1`, then `scp server/dist/pcserver <you>@<vps>:/opt/pcserver/pcserver`.
- [ ] V3. On the VPS: create user `pcserver`, copy `deploy/pcserver.service` to `/etc/systemd/system/`, copy `pcserver.env.example` to `/etc/pcserver/pcserver.env` and set `PCS_DOMAIN`, then `sudo systemctl enable --now pcserver`.
- [ ] V4. `journalctl -u pcserver -f` shows a certificate being obtained. `https://<domain>/healthz` answers `ok` with a valid certificate (check the padlock).
- [ ] V5. `ps`/`htop`: the process uses well under 100 MB.

**First admin and PC pairing**
- [ ] A1. On the VPS: `sudo -u pcserver pcserver admin-invite`. Open the printed link on **your** phone, register the passkey with your fingerprint. Then `https://<domain>/admin` shows the login; fingerprint → you are in, but the page says "PC sedang mati" (not paired yet).
- [ ] A2. On the VPS: `pcserver pair --name Rumah` prints a code. On the PC open the setup app → status page → "Hubungkan VPS", enter the address and code, "Hubungkan". Within 10 seconds the state says connected.
- [ ] A3. On your phone `https://<domain>/admin` now shows the dashboard. A Telegram message tells you a new admin session started through the VPS.
- [ ] A4. Pengaturan → Passkey: add a second passkey (spare phone or computer) from "Tambah passkey". Removing the last passkey is refused.
- [ ] A5. Sign out and in again with and without "Ingat perangkat ini": with it, still signed in after closing the browser and after restarting the PC service; without it, the session ends after 12 hours (check `admin_sessions` expiry, or wait).
- [ ] A6. Home Wi-Fi, `http://<PC IP>:5050/admin` still asks for the authenticator code, "Ingat perangkat ini" survives a service restart, and 5 wrong codes give a wait.

**Linking a child phone**
- [ ] L1. On the PC sign in as K (child). Tray or widget → "Hubungkan HP": a QR and a 2:00 countdown appear.
- [ ] L2. Scan with the child phone's camera: the page asks "Hubungkan HP ini ke akun K?". Tap link: the Agent says "Terhubung", Telegram says "HP baru terhubung ke akun K", Beranda shows the strip.
- [ ] L3. On that phone open `https://<domain>/request`: it shows K, no "Saya:" picker. Add `?user=A` by hand: still K.
- [ ] L4. Show a second QR and wait 2 minutes 5 seconds before scanning: "Kode kedaluwarsa". Scan a fresh one twice: the second scan fails.
- [ ] L5. Pengaturan → Perangkat lists the phone under K. Press "Cabut": the phone's next action fails and it shows the not-linked page.
- [ ] L6. Link 5 phones to K (or simulate): the sixth is refused with a clear message.
- [ ] L7. Sibling check: sign in as A on the same PC in another session, try to start a link while K's window is open: A's QR is for A, never K.

**PC off and the queue**
- [ ] Q1. Stop the service. `https://<domain>/admin` on your phone shows "PC sedang mati" with the device list; revoke works from there.
- [ ] Q2. On the linked child phone the portal shows "PC sedang mati". Send a time request: "Dikirim saat PC menyala". A second one is refused.
- [ ] Q3. Start the service: within a minute the request reaches you (Telegram and web) exactly once, and the phone shows it as sent.
- [ ] Q4. Repeat Q2, wait past midnight before starting the service: the request is dropped with an explanation on the phone.
- [ ] Q5. Switch the PC's Wi-Fi off for 2 minutes while the service runs: the VPS shows it off, then connected again by itself.

**Security**
- [ ] S1. From a laptop on the home Wi-Fi: `curl -H "X-PC-Identity: ..." http://<PC IP>:5050/api/admin/dashboard` is 401 (when authenticator is on).
- [ ] S2. As a child account on the PC, try to open `C:\ProgramData\ParentalControl\parentalcontrol.db`: access denied. The widget, tray, popups and the Agent still work (decision 10).
- [ ] S3. `curl https://<domain>/api/agent/status` is 404. `curl -X POST https://<domain>/auth/logout -H "Origin: https://evil.test"` is 403.
- [ ] S4. On the VPS: `sudo -u pcserver pcserver backup --out /tmp/b.db` works, and `ls /var/lib/pcserver/backups` shows a copy the next morning.
- [ ] S5. Update drill: build a new binary, run `deploy/update.sh`: the tunnel reconnects by itself and your admin session survives.
- [ ] S6. Lost-passkey drill: remove all passkeys but one test passkey, then `pcserver admin-invite` and re-enrol.
