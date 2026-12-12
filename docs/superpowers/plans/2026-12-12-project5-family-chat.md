# Project 5: Family Chat, Mandatory Phone Link and PWA Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A PWA on the VPS where the family chats (group plus a 1-on-1 per child, admin reads all), requests and approvals appear as cards, and children's phones must be linked. The chat keeps working with the home PC off; on the PC the Agent opens the same pages with a Windows-session identity.

**Architecture:** A **generic chat core** (`server/internal/chat`, `server/internal/push`) with persons, conversations, members, messages, media, push, retention and a WebSocket hub, importing nothing parental. A **family adapter** (`server/internal/family`) adds identity wiring, the admin-reads-all policy, request/turn/link cards, snapshots, quick actions, PC sessions, link rules. The PC stays the source of truth for rules and approvals and talks to the VPS over the project 4 tunnel with a few new RPC ops. Mandatory link is enforced on the PC by one `LinkGate` and one `ChildAllowance`. All new wire shapes are fixed by golden JSON fixtures that both sides test against.

**Tech Stack:** Go 1.24+ (installed here: 1.27.1) with the project 4 modules plus `golang.org/x/image` (WebP header), `golang.org/x/crypto/argon2`, `github.com/SherClockHolmes/webpush-go` (or a hand-written RFC 8291/8292 sender if it does not resolve); .NET 8 (net8.0-windows), SQLite, WPF, plain ES modules, `node` for JS gates. No Docker anywhere.

**Spec:** `docs/superpowers/specs/2026-12-12-project5-family-chat-design.md`. Its "Design" sections are what this plan builds; its "Decisions" recommendations are built as written unless the owner changed them.

## Global Constraints

- Branch: `feat/project5-family-chat`, based on `main`. First step of Task 1: `git switch -c feat/project5-family-chat main`, then bring this spec and plan onto it (cherry-pick the `docs: add project 5 spec and plan` commit).
- Commit messages carry **no** `Co-Authored-By` or other attribution lines. Do not push.
- **Never run Docker** (no `docker build/run/compose`, no Docker Desktop, no WSL containers), not even as a gate. The image is built only by `.github/workflows/server-image.yml`. Check the Dockerfile by reading it; check the binary with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`.
- Never stop, restart or reconfigure the installed ParentalControl service and never touch `C:\ProgramData\ParentalControl`. Tests and manual runs set `PARENTAL_CONTROL_DATA_DIR` (.NET) and `PCS_DATA_DIR` (Go) to scratch folders, and `PARENTAL_CONTROL_WEB_PORT` to a free port.
- Domain, ports, paths, limits are configuration (`PCS_*`) or `app.Limits`, never literals. `pc.example.com` appears only in docs and `pcserver.env.example`.
- Go gates, run in `server/`: `go vet ./...` and `go test ./... -race -count=1` → exit 0; `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` → exit 0. No cgo anywhere.
- .NET gates: `dotnet build ParentalControl.slnx -c Debug` → 0 errors; `dotnet run --project tests/ParentalControl.Tests -c Debug` → ends `ALL ASSERTIONS PASSED`, exit 0 (`UpdateService CheckForUpdatesAsync` may fail with GitHub "Forbidden": rerun once).
- UI gate for XAML tasks: `dotnet run --project tests/ParentalControl.UiSmoke -c Debug -- <empty scratch folder>` → exit 0; open the PNGs of changed screens at 125% scale.
- JS gates (any task touching `wwwroot`, `server/internal/web`, `server/internal/chat/ui`, `server/internal/family/ui`): `for f in $(git ls-files -co --exclude-standard '*.js' '*.mjs'); do node --check "$f" || echo "FAIL $f"; done` → no `FAIL`; `node --test tests/web/` → pass; i18n key parity for every `id.json`/`en.json` pair.
- Existing identifiers, columns and API fields keep their names. Schema and API changes are additive (a `NOT NULL` column needs a default).
- Strings are keys in both languages: VPS pages in `server/internal/chat/ui/assets/i18n/{id,en}.json` and `server/internal/family/ui/assets/i18n/{id,en}.json`; PC web in `wwwroot/i18n/{id,en}.json`; Agent/WPF in `src/Shared/Strings.{id,en}.xaml`. Never "grace", "bonus" or "extension" in user-facing text. No emoji in UI chrome (emoji in user messages are fine). Colours from tokens, no `innerHTML`, no `alert`/`confirm`, no gradients, controls at least 40 px high (primary 44 px).
- **Core boundary:** `server/internal/chat` and `server/internal/push` never import `auth`, `devices`, `tunnel`, `app`, `family`, `web`, and contain no `sid`, `child`, `grace`, `turn`, `queue`, `PC` in non-test, non-comment code. The family adapter is the only place that knows both sides. Enforced by Task 1's guard test.
- Secrets and content are never logged: message bodies, image names, push endpoints and keys, PINs, tokens, cookies. Secrets are stored hashed (tokens, PIN) or in `server_kv` (VAPID, which must survive restore).
- Security and size values: message **2000** characters, **20** messages a minute per sender; image hard cap **1.5 MiB** (+150 KB thumbnail), longest side **2048** px, **30** images a day and **6** an hour per child (admin 100 a day), 4 concurrent uploads, uploads refused at **<10%** free disk; WebSocket ping **25 s**, dead at **60 s**, frame ≤ **64 KiB**, at most **50** sockets; retention default **3** months (1, 2, 3, 6, 12), job at `PCS_RETENTION_TIME` default **03:40**; push TTL **24 h**, coalesce **10 s**, drop after **5** failures, queue **500**, workers **4**; PC-session token **60 s** single use, PC-session cookie **12 h**; admin-created link **10 min**; PIN 4–6 digits, **5** wrong tries → **15 min** lock, unlock **30 min** idle; `link_free_minutes` default **15**, `link_cover_idle_minutes` **3**, reopen every **10 min**, Agent-absent-in-cover **60 s**; link-screen heartbeat **15 s**, believed **20 s**; one active phone per child; pending phone expires after **7 days**; snapshot every **60 s** and on change, "per HH:mm" when older than **2 min**; quiet hours default children **21:30–06:30**.
- New wire names (both sides, fixtures in `server/internal/family/testdata/rpc/`): PC→VPS RPC `fam.snapshot`, `fam.card.upsert`, `fam.session.create`; VPS→PC RPC `fam.unread`; unchanged P4 ops `link.create`, `devices.list`, `devices.revoke`, `devices.approve`, `device.linked`, `device.revoked`. WebSocket `/ws/chat`; cookies `__Host-pc_admin`, `__Host-pc_device`, `__Host-pc_unlock`. Tunnel allow-list is unchanged: **chat routes are served by the VPS and are never forwarded.**
- Offline outbox values: **50** items and **10** images (≤ 300 KB) per device; pending asks expire after **24 h**, messages older than **7 days** ask "Kirim ulang?"; flush on socket `ready`, `online`, `visibilitychange`, every **30 s** while visible; IndexedDB database `pcchat-outbox`, cleared on logout, revoke and PIN lock. Ask de-duplication rows live **48 h**. VPS monitor: check every **60 s**, `vps_alert_minutes` default **5** (0 = off), **one** alert and **one** recovery per outage, `GET /healthz?deep=1` timeout **5 s**.
- Tunnel protocol stays `v: 1`; every change is an additive field or a new RPC op (an old PC or VPS ignores what it does not know).

## Review Focus

- A child opens another child's direct chat, an image of another conversation, or sends with someone else's person id or conversation id → 403/404 on every REST route and WebSocket frame. Test in Task 4 (route table enumerated with two children).
- `internal/chat` imports a parental package, or names `sid`/`child`/`turn` → the guard test fails the build (Task 1).
- The service worker caches `/api/*`, `/auth/*`, an image or any non-GET → node test fails (Task 3).
- The Agent asks `chat/open` for a sibling (body carries another name or SID) → the token is for the TCP owner's SID only (Task 13).
- An unlinked Required child on a PC: 15 minutes used, cover appears, no "limit reached" lock fires; link on the phone → cover closes, quota is the normal one; VPS down → no cap; service restart before the tunnel is up keeps the last known state (Tasks 2 and 8).
- A request decided in Telegram while the chat card is open → the card shows the real state; two admins tapping Approve → one grant (Task 9).
- An ask queued with the PC off is applied once after a reconnect that dies between submit and ack; its card goes `queued` → `pending` without a duplicate card (Task 9).
- Retention deletes files and rows in batches, can be killed halfway and re-run, and never touches `chat_person`, `devices` or `passkeys` (Task 11).
- A message or ask sent from the outbox is acknowledged on the server but the acknowledgement is lost, then the phone retries (also ten concurrent retries) → exactly one message or one ask and one card; the outbox clears after the first answer (Tasks 3, 4, 9, 15).
- The VPS is down for 4 minutes: no alert; for 6 minutes: one alert; for an hour: still one alert; when it returns: one recovery message with the length; PC internet down: nothing blamed on the VPS; a PC restart mid-outage does not alert twice (Task 19).
- Second phone: pending, card, approve revokes the old one in one transaction; reject leaves the old one; `pc` devices never count as a linked phone (Tasks 12 and 2).

## File Map

```
server/internal/store/migrations/005_chat.sql, server/internal/chat/{doc.go,person.go,conv.go,policy.go,kinds.go,hooks.go,env.go,guard_test.go,ui.go},
  server/internal/family/{doc.go,register.go,testdata/rpc/*.json}, server/internal/push/doc.go            T1
Core/Links/{LinkGate,ChildAllowance,ChildLinkState}.cs, Core/Data/{DatabaseManager,SettingsRepository}.cs,
  Core/Models/EventType.cs, the 14 ChildStatus call sites, tests/.../Phase5/AllowanceChecks.cs             T2
server/internal/chat/ui/assets/{sw.js,manifest.webmanifest,icons/*,js/{imagepack,install,swrules}.js},
  tests/web/{imagepack,sw,install}.test.mjs                                                                T3
server/internal/chat/{auth.go,msgs.go,read.go,rest.go,ratelimit.go,msgs_test.go}, server/internal/family/{identity.go,persons.go,policy.go} T4
server/internal/chat/{images.go,imgmeta.go,storage.go,fsstat_linux.go,fsstat_other.go,*_test.go}          T5
server/internal/push/*, server/internal/chat/notify.go, server/cmd/pcserver/push.go                       T6
Service/Chat/{ChatBridge.cs,SnapshotBuilder.cs}, Core/Services/RequestDecision.cs (partial schedule),
  Service/Web/WebServerHost.cs (resolve-request fields only), Service/Tunnel/TunnelWorker.cs (op wiring),
  Service/TurnWorker.cs (escalation hook)                                                                   T7
Service/{UsageMonitorWorker,SessionTracker}.cs, Service/Web/LinkEndpoints.cs, Agent/{LinkWindow,LinkCoverWindow,
  AgentController}.cs, Shared/Strings.*.xaml, tests/UiSmoke/*                                              T8
server/internal/family/{cards.go,snapshot.go,ask.go,actions.go}                                           T9
server/internal/chat/{hub.go,frames.go,hub_test.go}                                                       T10
server/internal/chat/{retention.go,admin.go}, server/cmd/pcserver/main.go (retention start)               T11
server/internal/family/{links.go,pcsession.go,pin.go}, server/internal/devices/devices.go (kind,cap,approve) T12
Service/Chat/PcSessionEndpoints.cs, Agent/{AgentController,WidgetWindow}.cs, Shared/Strings.*.xaml        T13
Service/Web/{RequestState,WebServerHost}.cs, Core/Services/PortalUser.cs, wwwroot/{js/request.js,
  js/admin/tabs/settings.js,js/admin/main.js,i18n/*.json}, Agent/AgentController.cs (OpenRequestPage)      T14
server/internal/chat/ui/{chat.html,assets/js/*,assets/css/*,assets/i18n/*}                                T15
server/internal/family/ui/{assets/js/*,assets/css/*,assets/i18n/*}                                        T16
server/internal/web/web.go (routes), server/internal/app/app.go (per-route CSP, /healthz?deep=1), pages/{unlinked,link}*,
  server/cmd/pcserver/serve.go                                                                            T17
tests/.../Phase5/{EndToEndChecks,GuardChecks5}.cs, README.md, CONTEXT.md, GLOSSARY.md, handoff doc,
  server/deploy/README.md                                                                                  T18
Service/Tunnel/VpsHealthMonitor.cs, Service/Program.cs (one registration line), Core/Data/SettingsRepository.cs
  (vps_alert_minutes, vps_outage_since), Core/Models/EventType.cs, tests/.../Phase5/VpsMonitorChecks.cs      T19
```

(Web paths for the PC pages are under `src/ParentalControl.Service/wwwroot/`; .NET paths are under `src/ParentalControl.<Project>/` unless they start with `tests/`.)

## Waves

| Wave | Runs in parallel | Why it is safe | Suggested model |
|---|---|---|---|
| 1 | T1, T2, T3 | T1 is only `server/` Go (migration, core and family skeletons, fixtures); T2 is only .NET Core and the allowance call sites; T3 is only JS/PNG files under `server/internal/chat/ui/assets` plus `tests/web` (T1 creates `ui.go` with the embed and one placeholder file, T3 only adds files) | Sonnet for T1, T2; Haiku for T3 |
| 2 | T4, T5, T6, T7, T8 | T4 owns auth/messages/REST files of `internal/chat`; T5 images and storage files; T6 `internal/push` plus `notify.go`; each adds its own files and its own `Register` call from the skeleton T1 left. T7 and T8 are .NET and disjoint: T7 Service/Chat, RequestDecision and the op wiring in `TunnelWorker`; T8 enforcement files, Agent link windows. Neither edits `WebServerHost.cs` beyond the lines named in their task | Sonnet for all; T3-style UI work is not in this wave |
| 3 | T9, T10, T11, T12, T13, T14, T19 | T19 is one new .NET file plus a line in `Program.cs`. Go: T9 family cards/snapshot/ask/actions, T10 hub, T11 retention/admin, T12 family link/pcsession/pin (the only editor of `devices.go` in this wave). .NET: T13 Agent + PcSessionEndpoints, T14 PC web + request portal + settings UI (the only editor of `RequestState.cs`, `PortalUser.cs`, `request.js`, `settings.js` in this wave; it also adds the `vps_alert_minutes` field to the settings API and page for T19) | Sonnet for T9–T13; Haiku for T14's JS and for T19 |
| 4 | T15, T16, T17 | T15 generic chat UI, T16 family UI, T17 routes, headers and install pages. Three disjoint folders; i18n files are per folder | Sonnet for T15, T17; Haiku for T16 |
| 5 | T18 | Touches the whole tree | Sonnet |

Merge each wave into `feat/project5-family-chat` and rerun the Go and .NET gates before the next. T3's node tests and T8's UiSmoke are part of the wave gate.

---

### Task 1: Migration 005, generic chat core skeleton, family skeleton, boundary guard, RPC fixtures (Go)

**Files:** per the File Map. Branch setup as in Global Constraints.

**Interfaces (produced; Tasks 4–6, 9–12 use these):**
- `005_chat.sql` exactly as the spec's "Message storage" (all `chat_*`, `fam_*`, `server_kv`, the four `ALTER TABLE`s). It backfills: one `chat_person(role='admin')` when `admin_user` exists; `passkeys.person_id` = that person; one `chat_person(role='child', ref=sid)` per row of `children`; `devices.person_id` from `child_sid`; the `family` group and one `direct` conversation per child with members (admin and child participants). The migration is idempotent on an empty database (no admin, no children).
- `chat.Env{DB *store.DB, Log *slog.Logger, Now func() time.Time, Limits Limits, Authenticate func(*http.Request) (Principal, bool), Policy Policy, Pusher Pusher}` and `chat.Register(mux *http.ServeMux, env *Env) *Core`. `chat.Principal{PersonID int64, Role, Method, CredentialID string}`.
- `chat.Policy` interface with a `DefaultPolicy` (members read/post, sender deletes within 15 min, nobody observes). `chat.RegisterKind(name string, k Kind)` with `Kind{Validate func(body string, payload json.RawMessage) error, PushText func(m Message) string}`; built-ins `text` and `image`. Hooks `OnMessage, OnPurge, OnRead` as `[]func` fields on `Env`.
- `chat.Person{ID, Role, DisplayName, Ref}`, `Core.EnsurePerson(ctx, role, ref, name) (Person, error)`, `Core.EnsureDirect(ctx, a, b int64) (convID int64, err error)`, `Core.EnsureGroup(ctx, key, title string, members []int64) (int64, error)`, `Core.AddObserver(ctx, convID, personID)`, `Core.CanRead(ctx, p Principal, convID int64) bool` (membership check; Task 4 builds all routes on it).
- `family.Register(mux, d app.Deps, core *chat.Core)` exists as an empty function (wired in `cmd/pcserver/serve.go` after `devices.Register`).
- Fixtures in `server/internal/family/testdata/rpc/`: `fam.snapshot.json`, `fam.card.upsert.json`, `fam.session.create.json`, `fam.unread.json`, `devices.list.json` (with `kind`, `status`, `personId`), each one valid args or reply with every field filled.

- [ ] **Step 1: Write the failing tests:**

```go
// internal/chat/guard_test.go
func TestChatCoreHasNoParentalImports(t *testing.T)   // go/parser over internal/chat and internal/push (non _test files): imports of auth, devices, tunnel, app, family, web → fail
func TestChatCoreNamesNoParentalConcepts(t *testing.T) // identifiers/strings (not comments) containing "sid","child","grace","turn","queue","pc_id" → fail, with the file and line
// internal/store/store_test.go
func TestMigration005OnEmptyDatabase(t *testing.T)     // Open(dir) → tables exist, schema_version = 5, no rows
func TestMigration005BackfillsAdminAndChildren(t *testing.T) // pre-seed admin_user, passkeys, children, devices at v4 → after Open: admin person, child persons with ref=sid, devices.person_id set, group + direct conversations with the right members
func TestMigration005Twice(t *testing.T)               // Open twice → unchanged
// internal/chat/person_test.go
func TestEnsureDirectIsIdempotentAndSymmetric(t *testing.T) // EnsureDirect(a,b) == EnsureDirect(b,a); one conversation row
func TestCanReadOnlyMembers(t *testing.T)              // member true, outsider false, observer true, closed member read-only
// internal/family/fixtures_test.go
func TestRPCFixturesParse(t *testing.T)                // every testdata/rpc/*.json unmarshals into its Go struct (family package types) and re-marshals equal
```

- [ ] **Step 2: Run `go test ./...` in `server/` → FAIL.**
- [ ] **Step 3: Implement** migration, packages and fixtures. `go get` the new modules (`golang.org/x/image`, `golang.org/x/crypto` argon2 is already available, the web-push library); `go mod tidy`. If the web-push module cannot be resolved, stop and report it: Task 6 then writes the sender by hand.
- [ ] **Step 4:** `cmd/pcserver/serve.go`: build the `chat.Core` and `family` registration after `devices.Register`; `Authenticate` is a stub returning false until Task 4.
- [ ] **Step 5: Gates → PASS** (vet, test -race, linux CGO-off build). **Commit** `feat(server): add chat schema, generic core skeleton, family adapter skeleton and RPC fixtures`

### Task 2: LinkGate, ChildAllowance and link state (.NET Core)

**Files:** per the File Map. This task owns the 14 `ChildStatus.Total/Compute` call sites for the **cap logic only**; Task 8 owns the enforcement behaviour in `UsageMonitorWorker`/`SessionTracker`.

**Interfaces (produced):**
- `SettingsRepository` keys: `link_mode_<sid>` (`required|remind|off`, default `required`), `link_free_minutes` (15), `link_cover_idle_minutes` (3), `link_reopen_minutes` (10), `link_failopen_notice` (event de-duplication). Helpers `GetLinkMode(sid)`, `SetLinkMode`.
- `DatabaseManager` adds `child_link_state(sid TEXT PRIMARY KEY, linked INTEGER, since TEXT, checked_at TEXT)`. `EventType` adds `LINK_CAP_STARTED, LINK_COVER, LINK_COVER_LOGOFF, LINK_SKIPPED_VPS_DOWN, LINK_PHONE_APPROVED`.
- `ChildLinkState.Get(sid)`, `Set(sid, linked, since)`, `Reconcile(IEnumerable<DeviceRow> fromVps)` (rows of `devices.list`: counts only `kind=="phone" && status=="active"`; children with no row become unlinked).
- `LinkGate.Evaluate(user, tunnelConnected, vpsPaired, now, usedMinutes, freeMinutes, linkScreenActive) → LinkGateResult{State: None|Capped|Cover, FreeMinutes, Reason}`: `None` unless mode `required`, paired, tunnel connected **now**, and not linked per last known state; `Capped` while `used < free`; `Cover` when `used ≥ free`.
- `ChildAllowance.Total(user, dailyMinutes, usage, gateResult) → (int Total, bool Capped)` = `min(ChildStatus.Total(...), free)` when capped. `ChildAllowance.Compute(...)` the capped analogue of `ChildStatus.Compute`.
- A table in the task's commit message (and `docs`) classifies each of the 14 call sites: **child-facing or enforcement → `ChildAllowance`** (`UsageMonitorWorker`, `SessionTracker` ×4, `RequestState`, `TurnRules`, `TurnService`, `WebServerHost` portal/agent status lines 93 and 278); **admin dashboard → real `ChildStatus` plus a `capped` flag** (`WebServerHost` 647 and 671); `BonusGrant` keeps `ChildStatus` (a grant raises the real total, the cap still applies).

- [ ] **Step 1: Write the failing tests** in `tests/ParentalControl.Tests/Phase5/AllowanceChecks.cs` (`static void Run()`, called from `Program.cs` after Phase 4):

```csharp
Debug.Assert(LinkGate.Evaluate(kid, tunnelConnected:true, paired:true, now, used:0, 15, false).State == LinkGateState.Capped, "Required + unlinked is capped");
Debug.Assert(LinkGate.Evaluate(kid, true, true, now, used:15, 15, false).State == LinkGateState.Cover, "Used up → cover");
Debug.Assert(LinkGate.Evaluate(kid, tunnelConnected:false, true, now, 99, 15, false).State == LinkGateState.None, "VPS unreachable → no limit");
Debug.Assert(LinkGate.Evaluate(kid, true, paired:false, now, 99, 15, false).State == LinkGateState.None, "Not paired → no limit");
// Remind and Off never cap; a linked child never caps; a `pc` device row does not count as linked (Reconcile).
// Total: daily 120, free 15, used 10, capped → total 15, remaining 5; linked → total 120, remaining 110 (the 15 stay inside).
// Bonus +30 while capped → still 15 (the cap wins); after linking the bonus counts.
// Reconcile: devices.list with a pending phone and a revoked phone → still unlinked; one active phone → linked.
// Restart: state read from child_link_state before any Reconcile → same decision (no flash).
// linkScreenActive:true → the caller must not charge usage (the result carries DoNotCharge=true).
```

- [ ] **Step 2: Run → compile failure.** **Step 3: Implement**; replace the call sites per the table. Keep `ChildStatus` untouched (admin and tests still use it).
- [ ] **Step 4: Gates → PASS** (build 0 errors, tests). **Commit** `feat(core): add the phone link gate and a capped allowance for children`

### Task 3: PWA shell files and pure JS modules (JS, PNG)

**Files:** per the File Map. No Go and no .NET.

**Interfaces (produced; Tasks 15 and 17 consume):**
- `sw.js`: precache list injected as a constant `PRECACHE` (placeholder array replaced by Task 17's build step; the file works with an empty list), versioned cache name `pcchat-<version>`. Pure decision function exported for the test as `decide(request) → 'cache' | 'network' | 'offline-fallback'`, in `swrules.js` (imported by `sw.js` with `importScripts`-compatible code, or inlined and mirrored by the test). Rule: `cache` only for GET same-origin URLs in `PRECACHE`; everything else `network`; navigations that fail → `offline-fallback`.
- `manifest.webmanifest`: `name` "Parental Control Keluarga", `short_name` "Keluarga", `start_url:"/"`, `scope:"/"`, `display:"standalone"`, `lang:"id"`, colours from `tokens.css` (read in the test), icons 192/512 `any`, 512 `maskable`.
- `icons/icon-192.png`, `icon-512.png`, `icon-maskable-512.png`: generated once from the brand mark (`icon.ico`) with a node script (`tests/web/tools/make-icons.mjs`, committed; PNG written with a tiny encoder or `sharp` only if already a dev dependency, else hand-rolled); ink background, gold mark, maskable with 20% safe padding.
- `imagepack.js`: `planSize(w, h, maxSide=1600) → {w,h}`, `qualityStep(sizeBytes, q) → q'` (0.78 → 0.5 floor, target ≤ 300 KB), `chooseMime(blobType) → 'image/webp'|'image/jpeg'`, `pack(file, {thumb:320}) → Promise<{file, thumb, w, h, mime}>` (uses `createImageBitmap` and canvas; the pure helpers are what is tested).
- `outbox.js`: the pure core of the offline outbox over an injected storage adapter (`{getAll, put, delete}`; the real one wraps IndexedDB `pcchat-outbox`, the test one is a Map): `enqueue(item)` (assigns `clientId` with `crypto.randomUUID` or 128 random bits, enforces 50 items / 10 images, returns the pending item for immediate display), `next(conv)` per-conversation order, `markSending/markDone/markFailed(error)`, `shouldSend(item, now)` (asks older than 24 h → `expired`, messages older than 7 days → `needs-confirm`), `clear()`, and `flush(send)` which sends in order and stops a conversation's line only on a network error (a permanent error marks that item `failed` and goes on). `send` is injected (`fetch` or socket), so the test drives it with a flaky fake.
- `install.js`: state machine `installState({standalone, isIOS, hasPrompt, linked, dismissedSession}) → 'none' | 'banner' | 'prompt-button' | 'ios-steps'` plus `captureInstallPrompt(window)` helper (stores `beforeinstallprompt`, exposes `prompt()`), `isStandalone()` (`matchMedia('(display-mode: standalone)')` or `navigator.standalone`).

- [ ] **Step 1: Write the failing tests** in `tests/web/` (`node --test`):

```js
// sw.test.mjs
test('API, auth, ws, images, admin pages and non-GET are never cached')  // for each of /api/chat/msgs, /api/chat/img/ab, /auth/session, /ws/chat, /admin, /v/login.html, POST /api/chat/msgs, a request with Authorization → decide() === 'network'
test('only precached same-origin GETs come from cache')
test('a failed navigation falls back to the offline page')
test('activate deletes older cache names')                                // fake caches object
test('push event shows exactly one notification with tag and url')       // fake registration.showNotification
// imagepack.test.mjs: planSize keeps aspect, never upscales, 4000x3000 → 1600x1200, portrait 3000x4000 → 1200x1600; qualityStep stops at 0.5; chooseMime('image/png') → 'image/jpeg' (Safari fallback), ('image/webp') → webp.
// install.test.mjs: Android with prompt after link → 'prompt-button'; iPhone Safari tab unlinked → 'ios-steps'; iPhone standalone → 'none'; desktop tab → 'banner'; dismissed this session → 'none'; standalone anywhere → 'none'.
// outbox.test.mjs: items keep order per conversation; a lost ack then retry sends the same clientId (idempotent) and the second answer is treated as success; permanent error → failed and the next item still sends; network error → pending and flush stops; 51st item and 11th image refused with a clear code; 24 h ask expiry; 7-day message needs confirmation; clear() empties; flush is re-entrant safe (two triggers at once send each item once).
// manifest.test.mjs: manifest parses; icons exist and are PNGs of the stated sizes; theme_color equals a token in tokens.css.
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** `sw.js` has no `fetch` handler branch that calls `cache.put` except for `PRECACHE` URLs at install time. **Step 4: Gates** (`node --check`, `node --test tests/web/`). **Commit** `feat(chat-ui): add the PWA shell, service worker rules, image packing and install logic`

### Task 4: Authentication seam, conversations, messages, read receipts, REST (Go, core + family identity)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 1 `Env`, `Policy`, `Person`, `CanRead`; project 4 `auth.Identify`, `devices.Service.Compose`.
- Produces (core): REST on `mux`, all requiring `Authenticate`: `GET /api/chat/me` → `{personId, role, name, method, convs:[{id, kind, title, unread, lastMsgId, members:[{personId,name,role,mode}]}]}`; `GET /api/chat/msgs?conv=&before=&after=&limit=` (≤ 50, ordered by id, respects `since_msg_id`; tombstones included); `POST /api/chat/msgs {conv, clientId, kind, body, replyTo, imageId, payload}` (idempotent by `(sender, clientId)`; kind validated by the registry; 2000 chars; 20/min per sender; closed members refused; calls `Policy.CanPost`, then hooks, then `Pusher` (nil-safe)); `POST /api/chat/read {conv, upTo}` (monotonic; observers ignored; fires `OnRead`); `POST /api/chat/delete {msgId}` (tombstone via `Policy.CanDelete`). Every unsafe method also needs `CheckOrigin`. Errors are JSON `{code}`.
- Produces (family): `family.identity.go`: `Authenticate` = admin session (`auth.Identify`) → admin person; device cookie (`devices.Service.Compose`) → `devices.person_id` (device `kind` `phone` or `pc`) → child person; a pending or revoked device is not authenticated. `family.persons.go`: on `tunnel.OnHello` (chained with the queue's hook, not replacing it) `EnsurePerson(child, ref=sid, name)` for each child, `EnsureDirect(admin, child)`, `EnsureGroup("family", ...)` and members added; a child missing from a later `hello` gets `chat_member.closed_at` and `chat_person.disabled_at`. `family.policy.go`: `FamilyPolicy`: the admin may delete anything; a child may delete their own message within 15 minutes (hidden from other children, admin keeps the original text in `payload.original` until retention; the tombstone shown to children says "dihapus"); admin is added as `observer` to any non-admin conversation (`OnConversationCreated`); quiet hours from `chat_person_pref`.
- The admin person is created when the first passkey is enrolled (a hook in `auth` enrol-finish calls `core.EnsurePerson(admin)`; backfill from Task 1 covers an existing install).

- [ ] **Step 1: Write the failing tests** in `internal/chat/msgs_test.go` and `internal/family/identity_test.go` (use `httptest`, two children, one admin, a fake `Authenticate` in the core tests; the real wiring in the family tests):

```go
func TestEveryRouteRefusesOutsiders(t *testing.T)            // table of every /api/chat route × {no auth, child B on child A's direct conv, child A on the admin-only observer conv} → 401/403/404, never 200
func TestSenderComesFromTheSessionNotTheBody(t *testing.T)   // body carries another person id and conv → ignored / refused
func TestSendIsIdempotentOnClientId(t *testing.T)            // same clientId twice → one row, same id returned
func TestTenConcurrentRetriesPostOnce(t *testing.T)          // 10 goroutines send the same clientId → one row, one push, ten identical answers
func TestOrderingAndPaging(t *testing.T)                     // 120 messages: before/after/limit 50 return the right slices; since_msg_id hides older history for a late joiner
func TestReadMarkOnlyMovesForward(t *testing.T)
func TestObserverDoesNotProduceReceipts(t *testing.T)
func TestReplyToDeletedOrPurgedIsSafe(t *testing.T)
func TestTextLimitAndRateLimit(t *testing.T)                 // 2001 chars → 400; 21st message in a minute → 429 with Retry-After
func TestClosedMemberReadOnly(t *testing.T)
func TestChildDeleteWithin15MinutesHidesFromSiblingsAdminKeepsOriginal(t *testing.T)
func TestAdminDeleteLeavesTombstone(t *testing.T)
func TestHelloCreatesPersonsAndConversations(t *testing.T)   // fake PC hello with two children → persons, 2 directs, 1 group; second hello with one child → the other closed, history kept
func TestPendingAndRevokedDevicesAreNotAuthenticated(t *testing.T)
func TestPCDeviceAuthenticatesAsItsChild(t *testing.T)
func TestUnsafeMethodsNeedSameOrigin(t *testing.T)
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** Every query takes the person id from `Principal`; no handler reads a person id from the request. **Step 4: Gates → PASS.** **Commit** `feat(server): add chat conversations, messages, receipts and identity from admin session or device`

### Task 5: Images and storage statistics (Go, core)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 1 `Env`, `CanRead`, `Principal`.
- Produces: `POST /api/chat/images` (multipart `file`, `thumb`, field `conv`; returns `{imageId, w, h}`), `GET /api/chat/img/{id}[?t=1]`, `Core.DeleteImageFiles(ids []string)`, `Core.StorageStats(ctx) (Stats, error)` with `Stats{DiskTotal, DiskFree, ChatImageBytes, DBBytes, ImageCount, MessageCount, Oldest}` over an injectable `FS interface{ Statfs(path) (total, free uint64, err error) }` (`fsstat_linux.go` uses `syscall.Statfs`; `fsstat_other.go` stub for Windows builds). Attaching an image to a message is done by Task 4's `send` via `imageId` (this task adds `Core.AttachImage(ctx, imageID, convID, uploader) error`, which the send path calls; coordinate: Task 4 calls it through the `Kind` validator for `image`).
- `POST /api/chat/images` accepts an optional `clientId` field: the same `(uploader, clientId)` returns the same `imageId` (a retry from the outbox never stores the file twice).
- Layout `/data/chat/img/<aa>/<bb>/<id>.<webp|jpg>` and `<id>.t.<ext>`, modes 0600/0700. Magic-byte allow-list WebP and JPEG, header-only dimensions (`x/image/webp.DecodeConfig`, `image/jpeg.DecodeConfig`), 2048 px cap, size caps, metadata stripping (`imgmeta.go`: JPEG APP1/APP2/COM; WebP `EXIF`/`XMP ` chunks with RIFF size fix-up), limits per sender per day/hour, 4 concurrent uploads, `storage_low` at <10% free.

- [ ] **Step 1: Write the failing tests** (`images_test.go`, `imgmeta_test.go`; fixtures generated in code or committed under `testdata/img/`):

```go
func TestUploadAcceptsWebPAndJPEGWithinLimits(t *testing.T)
func TestUploadRejectsSVGPNGGIFAndRenamedFiles(t *testing.T)     // a PNG named .webp, an SVG with script, a GIF → 415 (by magic bytes)
func TestUploadRejectsOversizeAndHugeDimensions(t *testing.T)     // 1.5 MiB+1, 2049 px, a decompression-bomb-sized header → 413/422 without decoding pixels
func TestMetadataIsStripped(t *testing.T)                         // JPEG with GPS EXIF and a WebP with EXIF chunk → stored file has none; still decodes
func TestTruncatedWebPRejected(t *testing.T)
func TestServeNeedsMembership(t *testing.T)                       // sibling's session → 404; member → 200 with fixed Content-Type, nosniff, immutable private cache, CSP sandbox
func TestServeUnknownOrMalformedIdIs404(t *testing.T)             // "../x", wrong length, uppercase
func TestOrphanImageIsNotServedToOthers(t *testing.T)             // only the uploader can fetch an unattached image
func TestPerSenderDailyAndHourlyLimits(t *testing.T)
func TestRefusedWhenDiskLow(t *testing.T)                         // fake FS with 9% free → 507 storage_low
func TestUploadRetryWithSameClientIdReturnsSameImage(t *testing.T)   // ten concurrent uploads with one clientId → one file, one row, one imageId
func TestAtMostFourConcurrentUploads(t *testing.T)
func TestStorageStatsSumsFromTheTable(t *testing.T)               // no directory walk (inject a FS that fails on ReadDir)
func TestFilesAndDirsAreOwnerOnly(t *testing.T)                   // skipped on Windows
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement** streaming to a temp file in the same volume, then rename. **Step 4: Gates → PASS** (including the linux CGO-off build). **Commit** `feat(server): store chat images on disk with validation, metadata stripping and usage stats`

### Task 6: Web Push (Go, `push` package and core notifier)

**Files:** per the File Map.

**Interfaces:**
- Produces: `push.Service{Keys, Send(ctx, sub, payload) error}`; VAPID key pair generated on first start and stored in `server_kv` (`vapid_private`, `vapid_public`); `GET /api/chat/push/key`; `POST /api/chat/push/subscribe {endpoint, keys:{p256dh,auth}, hidePreview}` (bound to the caller's person and credential; endpoint host allow-list: `fcm.googleapis.com`, `updates.push.services.mozilla.com`, `*.push.apple.com`, `*.notify.windows.com`, `https` only; injectable for tests), `DELETE /api/chat/push/subscribe`, `POST /api/chat/push/prefs {hidePreview}`; `chat.Pusher` implementation `chat.Notifier` (`notify.go`): for each recipient except the sender decide push or not (live visible socket via a `Presence` interface the hub implements in Task 10; quiet hours from `chat_person_pref` and `Policy.QuietHours`; `urgent` payload flag and card kinds bypass), coalesce per conversation for 10 s, payload ≤ 1 KB `{title, body, tag, url, convId, msgId}`, preview rules from the kind's `PushText`, TTL 24 h, 4 workers, bounded queue of 500, 404/410 delete, 5 failures drop. `pcserver push rotate-keys` (new key pair, marks all subscriptions `needs_resubscribe` via `server_kv`, the page resubscribes on next open).
- Revoking a credential or logging out deletes that credential's `chat_push` rows (`chat.Env` hook `OnCredentialGone(credentialID)` that `devices`/`auth` call through the family layer; the call site is added in Task 12, the hook exists here).

- [ ] **Step 1: Write the failing tests** (`internal/push/push_test.go`, `internal/chat/notify_test.go`; a fake push service `httptest.Server`, fake clock, subscriber keys generated in the test so the test **decrypts** what it receives):

```go
func TestVAPIDKeysGeneratedOnceAndPersisted(t *testing.T)        // reopen the DB → same keys; restore a backup copy → same keys
func TestPayloadDecryptsAndHasHeaders(t *testing.T)               // TTL 86400, Authorization vapid, Content-Encoding aes128gcm, body ≤ 1 KB
func TestSubscribeRejectsNonAllowListedEndpoint(t *testing.T)     // http://169.254.169.254/..., https://internal.test/ → 400
func TestSubscriptionBelongsToItsOwner(t *testing.T)              // person B cannot delete person A's subscription
func TestSkipsPushWhenRecipientHasVisibleSocket(t *testing.T)
func TestQuietHoursSuppressChildPushNotAdminCards(t *testing.T)   // 22:00 child message from admin → no push; card to admin → push; urgent flag bypasses
func TestCoalescesWithin10SecondsPerConversation(t *testing.T)    // 3 messages → one push "3 pesan baru", tag conv-<id>
func TestHidePreviewAndImageText(t *testing.T)
func Test410RemovesSubscriptionFiveFailuresDrop(t *testing.T)
func TestSenderNeverPushedToSelf(t *testing.T)
func TestQueueOverflowDropsWithoutBlockingSend(t *testing.T)
func TestRotateKeysForcesResubscribe(t *testing.T)
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement** with the library (or by hand per Task 1's finding). **Step 4: Gates → PASS.** **Commit** `feat(server): send web push with VAPID keys kept in the database`

### Task 7: ChatBridge: snapshots, card upserts, unread, partial schedule approval (.NET)

**Files:** per the File Map. `WebServerHost.cs`: only the `resolve-request` handler's body parsing (optional `minutes`, `start`, `end` for `schedule_change`). `TunnelWorker.cs`: only registering the `fam.unread` handler and calling `ChatBridge` on connect.

**Interfaces:**
- Consumes: Task 1 fixtures; project 4 `ITunnelRpc`, `TunnelWorker.Current`.
- Produces: `ChatBridge` (static, with an injectable `Func<ITunnelRpc?>` like `LinkEndpoints.Rpc`): `PushSnapshotAsync(reason)` (builds the payload of `fam.snapshot.json` from `SnapshotBuilder`: per child `{sid, name, remainingMin, usedMin, totalMin, today{minutes,start,end,isException}, week[], active, locked, linkMode, capped}`, `asOf`; sent on tunnel connect, on sign-in/out, lock, grant, request decision, and every 60 s while a child is signed in; coalesces bursts to one per 2 s); `UpsertCard(GraceRequest|TurnRequest, state)` called after `RequestSubmission` success (with `queueSeq` when applied from the queue), after every `RequestDecision.Apply` and `TurnService.Decide` result (any channel: web, Telegram, chat), and from `TurnWorker` on `TurnEffectKind.Escalated`; `fam.unread` handler stores `{childSid → count}` in memory for the Agent. Failures never block the original action (fire-and-forget with a short retry list capped at 50 pending upserts; a full resync of open requests happens at every connect).
- `RequestDecision.Apply` gains optional `ScheduleOverride(minutes, start, end)` used only for `schedule_change`; absent → exactly today's behaviour. `resolve-request` accepts it (validated: 1–480 minutes, `TimeInput`).
- Mapping table in code comments: `GraceRequest.Status` PENDING/APPROVED/DECLINED → card `pending/approved|partial/declined`; `TurnStatus` ASKING/ESCALATED → `pending`, COUNTDOWN/HANDOVER/DONE → `approved`, DECLINED → `declined`, CANCELLED → `cancelled`.

- [ ] **Step 1: Write the failing tests** (`Phase5/ChatBridgeChecks.cs`, fake `ITunnelRpc` records calls; fixtures read from `server/internal/family/testdata/rpc/`):

```csharp
Debug.Assert(Last("fam.snapshot").Matches(Fixture("fam.snapshot")), "Snapshot has every field of the fixture");
Debug.Assert(NewExtensionRequest() → one fam.card.upsert {refKind:"grace", state:"pending", kind:"extra_time"}, "Submission upserts a card");
Debug.Assert(QueueApply of seq 7 → upsert carries queueSeq 7 and the same refId only once even if applied twice, "Queued ask links to its card");
Debug.Assert(DecideViaTelegramPath → upsert state approved/partial (minutes < asked) , "Any channel upserts");
Debug.Assert(Escalated turn → upsert {refKind:"turn", kind:"turn"} once, "Turn escalation card");
Debug.Assert(ResolveSchedule(approve, minutes:90, start:"09:00", end:"18:00") → exception row has 90m 09:00–18:00; without overrides unchanged, "Partial schedule approval");
Debug.Assert(RpcThrowsOffline → original submission still succeeds, no exception, "Bridge never blocks");
Debug.Assert(Snapshot bursts of 10 changes in 1 s → at most 1 call, "Coalesced");
Debug.Assert(Unread handler updates the in-memory count, "Unread");
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS** (build, tests; existing `Web API Routes` checks updated). **Commit** `feat(service): mirror requests, turns and a PC snapshot to the VPS chat`

### Task 8: Link enforcement and the Agent link windows (.NET + WPF)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 2 (`LinkGate`, `ChildAllowance`, settings, link state), project 4 `LinkEndpoints`, `TunnelWorker.Connected`.
- Produces:
  - `UsageMonitorWorker`/`SessionTracker` use `ChildAllowance`; when remaining is 0 **because of the cap** the worker sets the child's gate to `Cover` (logs `LINK_COVER`) instead of locking; the real limit still locks as today. Usage is not charged while `LinkScreen` is fresh (≤ 20 s).
  - `POST /api/agent/link/screen {open}` (loopback + `ResolveCallerSid`; marks `LinkScreen[sid]=now`). `GET /api/agent/status` gains `link: {mode, state: "none"|"capped"|"cover", freeMinutes, usedMinutes, coverIdleMinutes, reopenMinutes}`.
  - Service-side cover rules: Agent absent (no status poll) for 60 s while `Cover` → `SessionManager.LockSession`; cover with no input for `link_cover_idle_minutes` → log off with a notice and `LINK_COVER_LOGOFF`; `device.linked` → `ChildLinkState.Set`, gate `None`; on every tunnel connect `devices.list` → `ChildLinkState.Reconcile`; `LINK_SKIPPED_VPS_DOWN` is logged once per day per child when Required would have applied but the tunnel is down.
  - Agent: `LinkWindow` opens by itself on the first status poll after sign-in when mode ≠ off, the PC is paired and connected, and the child is unlinked; **Remind** shows a "Nanti" button (stores the date in `link_snooze_<sid>`, window stays closed until the next day); **Required** has no "Nanti" and, if closed, reopens every `reopenMinutes`. New `LinkCoverWindow` (full screen, topmost, large QR and 6-digit code, countdown to logoff, "Keluar" button) shown when `state == "cover"`, closed when it becomes `none`. While either window is the foreground window the Agent calls `link/screen` every 15 s. Strings `agent.link.*` in `Strings.id/en.xaml`.

- [ ] **Step 1: Write the failing tests** (`Phase5/EnforcementChecks.cs`, with fake clock, fake `TunnelWorker.Connected`, fake `SessionManager` delegates like `TurnWorker`'s):

```csharp
Debug.Assert(RequiredUnlinked_Used15_NoLimitReachedLock_ButCover, "Cap → cover, never the normal lock");
Debug.Assert(RealLimitStillLocksWhenLinked, "Linked child at the real limit still locks");
Debug.Assert(LinkScreenTimeNotCharged(), "20 s fresh heartbeat → no usage tick");
Debug.Assert(StaleHeartbeatCharges(), "Heartbeat older than 20 s → charged again");
Debug.Assert(DeviceLinkedEvent_ClosesCover_AndAllowanceIsNormal(), "Link → full quota");
Debug.Assert(AgentAbsentInCover60s_LocksSession(), "Killed Agent cannot beat the cover");
Debug.Assert(CoverIdle3Minutes_LogsOff_ActiveInputDoesNot(), "Idle logoff only");
Debug.Assert(VpsDown_NoCapAndEventLoggedOncePerDay(), "Fail-open is visible");
Debug.Assert(RemindSnoozeUntilNextDay(), "Nanti");
Debug.Assert(StatusPayloadMatchesAgentDto(), "link block in /api/agent/status");
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement** worker/endpoint changes, then XAML. **Step 4:** add `LinkWindow` (Required, Remind) and `LinkCoverWindow` to `tests/ParentalControl.UiSmoke`; open the PNGs at 125% (QR scannable by decoding the same string with QRCoder's data, as in project 4). **Step 5: Gates → PASS** (build, tests, UiSmoke exit 0). **Commit** `feat(service,agent): enforce the phone link with a cap, a cover window and automatic link windows`

### Task 9: Family cards, asks, snapshots, quick actions (Go, family)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 4 (`Core`, messages), Task 1 fixtures, project 4 `TunnelAPI`, `OfflineQueue.Enqueue`, `tunnel.RegisterOp`.
- Produces:
  - RPC ops (PC→VPS): `fam.snapshot` (stores `fam_snapshot`, broadcasts via the hub hook), `fam.card.upsert` (idempotent by `(ref_kind, ref_id)`, or by `queue_seq` for the first upsert of a queued ask; a final state never goes back to `pending`; creates the `chat_msg` of kind `card` in the child's direct conversation when new; pushes the admin for `pending`).
  - Kinds registered: `card` (payload `{cardId, kind, state, ...}`) and `system` (text line).
  - `POST /api/fam/ask {clientId, kind: extra_time|schedule|day_off|turn, minutes, reason, targetDate?, start?, end?}` (`clientId` is required; the first answer is stored in `fam_ask_dedupe` for 48 h and returned for every retry, so the PC and the queue see the ask once) (child, `Authenticate` role child, PIN-unlocked): PC online → `Forward` `POST /api/request` (or `/api/turn`) with the child's identity, returns the PC's answer and its error codes; PC offline → `OfflineQueue.Enqueue` (extension/schedule_change; day_off becomes `schedule_change` with the template from `server_kv` `dayoff_template`, default 480 min 07:00–22:00) and creates a `queued` card; `turn` refused with `turn.pc_off`. On `OnAck` applied/dropped the card becomes `pending`/`dropped` (the PC's own upsert then carries the request id).
  - `POST /api/fam/card/{id}/decide {action: approve|decline|partial, minutes?, start?, end?, reason?}` (admin only): `Forward` `POST /api/admin/resolve-request` (or `/api/admin/turn/resolve`) with admin identity; maps `AlreadyResolved` (409) to the card's true state; PC offline → 503 `pc_offline` and the card is unchanged. `link` cards are Task 12.
  - Quick actions (admin, PC online only): `POST /api/fam/actions {childSid, action: grant|take|lock|message, minutes?, text?, urgent?}` → `/api/admin/grant {userId...}` (userId comes from the snapshot's child list), `/api/admin/lock-session`, `/api/admin/prompt/send`; each adds a `system` line to the child's DM.
  - `GET /api/fam/snapshot` (child sees only their own entry; admin all) with `asOf`, `pcOnline`.
  - `fam.unread` is sent to the PC through `TunnelAPI.Notify` from an `OnRead`/`OnMessage` hook with the child's unread count (best effort).

- [ ] **Step 1: Write the failing tests** (`internal/family/cards_test.go`, `ask_test.go`, `actions_test.go`; fake PC client from project 4 answers `req` frames):

```go
func TestUpsertCreatesCardMessageOnceAndPushesAdmin(t *testing.T)
func TestUpsertNeverMovesFinalStateBackToPending(t *testing.T)
func TestQueuedAskCreatesQueuedCardThenPendingWithoutDuplicate(t *testing.T) // PC off → ask → card queued; PC connects, applies seq, upserts with queueSeq → same card, state pending, refId set
func TestAskForwardsWithChildIdentityAndShowsPCErrorCodes(t *testing.T)      // request.pending, request.limit_reached are passed through
func TestAskWhilePCOffQueuesAtMostOneOpenPerKind(t *testing.T)
func TestAskRetryReturnsFirstAnswerAndCreatesOneCard(t *testing.T)           // lost ack, then ten concurrent retries with one clientId → one PC request (or one queue row), one card; a different clientId with the same content still hits the normal one-pending rule
func TestAskWithoutClientIdIs400(t *testing.T)
func TestDayOffUsesTemplate(t *testing.T)
func TestTurnAskRefusedWhenPCOff(t *testing.T)
func TestDecideOnlyForAdmin(t *testing.T)                                    // a child session → 403
func TestDecideApprovePartialDeclineMapToResolveRequest(t *testing.T)        // the fake PC sees action, minutes and reason as sent; schedule partial carries start/end
func TestDecideAlreadyResolvedShowsTrueState(t *testing.T)
func TestDecideWhilePCOffIsRefusedAndCardUnchanged(t *testing.T)
func TestQuickActionsMapToAdminRoutesAndLeaveSystemLine(t *testing.T)
func TestQuickActionsNeedAdminAndOnlinePC(t *testing.T)
func TestSnapshotVisibilityPerRole(t *testing.T)                             // child sees own entry only
func TestSnapshotAsOfLabelFieldAndPcOnline(t *testing.T)
func TestUnreadNotifiesPCBestEffort(t *testing.T)
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS.** **Commit** `feat(server): request cards, asks with the offline queue, snapshots and quick actions`

### Task 10: WebSocket hub (Go, core)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 4 (`Authenticate`, send/read paths), Task 6 `Presence` interface.
- Produces: `GET /ws/chat` (upgrade requires `Origin == cfg.Origin`, an authenticated person, ≤ 50 sockets, 10 upgrades a minute per IP), frames exactly as the spec table (`ready`, `send`, `ack`, `msg`, `read`, `card`, `snapshot`, `focus`, `ping/pong`, unknown `t` ignored, reserved `call.*`); a `Hub` with `Broadcast(convID, frame)` and `ToPerson(personID, frame)` used by messages, read marks, card/snapshot upserts (family calls `Core.Hub()` through an interface), frame ≤ 64 KiB, per-socket write queue of 64 with drop-on-overflow → close (the client resyncs), 60 s read deadline refreshed by any frame, `Hub.Presence(personID) (visible bool)` implementing Task 6's interface from `focus` frames. Messages sent over the socket and over REST go through the same function. Disconnecting the PC tunnel pushes `ready.pcOnline`-style `snapshot` flag changes (`pcOnline`) via the family layer.

- [ ] **Step 1: Write the failing tests** (`hub_test.go`, `coder/websocket` clients):

```go
func TestUpgradeRefusesForeignOriginAndAnonymous(t *testing.T)
func TestReadyContainsMeAndConvs(t *testing.T)
func TestSendDeliversToMembersOnlyAndAcksSender(t *testing.T)    // child B's socket never sees child A's direct conversation
func TestReadFrameBroadcastsReceipt(t *testing.T)
func TestRestAndSocketSendShareOnePath(t *testing.T)             // REST send reaches socket clients
func TestFocusFrameDrivesPresence(t *testing.T)
func TestSlowClientIsDroppedNotBlocking(t *testing.T)
func TestOversizedFrameClosesSocket(t *testing.T)
func TestIdleSocketClosedAfter60Seconds(t *testing.T)            // injected clock
func TestSocketCapAndUpgradeRateLimit(t *testing.T)
func TestRevokedDeviceSocketIsClosed(t *testing.T)               // credential gone hook closes live sockets
func TestUnknownFrameTypeIgnored(t *testing.T)
func TestNoGoroutineLeakAfterClose(t *testing.T)
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS** (`-race` matters here). **Commit** `feat(server): add the chat WebSocket hub with presence and per-member delivery`

### Task 11: Retention job and admin settings (Go, core)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Tasks 4, 5 (`DeleteImageFiles`, `StorageStats`), Task 6 (`chat_push` cleanup).
- Produces: `chat.StartRetention(env, getenv)` goroutine (daily at `PCS_RETENTION_TIME`, default `03:40`, in `cfg.Location`; also callable as `Core.RunRetention(ctx, now) (Result, error)`), setting `retention_months` in `server_kv` (1, 2, 3, 6, 12; default 3), batches of 500 messages (files first, then rows), `OnPurge` hook, orphan images older than 1 h, directory sweep of unreferenced files, `chat_push` rows with `failures ≥ 5`, `fam_ask_dedupe` rows older than 48 h (through the family `OnPurge` sweep hook), WAL checkpoint and incremental vacuum, one audit row per run (counts and bytes only). Admin routes (`Policy.IsAdmin`-gated through `Principal.Role == "admin"`): `GET/POST /api/chat/admin/settings {retentionMonths, adminName, quietDefaults}`, `GET /api/chat/admin/retention/preview?months=N` → `{messages, images}`, `GET /api/chat/admin/storage`, `POST /api/chat/admin/retention/run` (admin button, same code path). `main.go` starts the job after the daily backup is scheduled.

- [ ] **Step 1: Write the failing tests** (`retention_test.go`, fake clock, temp data dir):

```go
func TestDeletesOldMessagesAndTheirFilesKeepsNew(t *testing.T)        // boundaries at exactly N calendar months
func TestRunCanBeKilledHalfwayAndRerun(t *testing.T)                  // cancel context after batch 1; rerun finishes; no row without file or file without row
func TestNeverTouchesPersonsDevicesPasskeys(t *testing.T)
func TestReplyToPurgedMessageStillRenders(t *testing.T)               // (API returns replyTo with no row; client placeholder)
func TestOnPurgeHookReceivesIDs(t *testing.T)
func TestOrphanImagesRemovedAfterOneHour(t *testing.T)
func TestSweepRemovesUnreferencedFilesOnly(t *testing.T)
func TestPreviewCountsWithoutDeleting(t *testing.T)
func TestOnlyAdminCanChangeSettingsAndAllowedValuesOnly(t *testing.T) // 4 months → 400; child → 403
func TestSchedulerRunsAtConfiguredTimeOnce(t *testing.T)
func TestStorageEndpointShapeAndLowDiskLevels(t *testing.T)           // amber <20%, red <10% fields
func TestRetentionLogsCountsNotContent(t *testing.T)                  // capture slog output
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS.** **Commit** `feat(server): delete old chat and images on a schedule, with admin settings and disk usage`

### Task 12: Family link rules, PC sessions, PIN (Go, family and devices)

**Files:** per the File Map. This task is the only editor of `devices/devices.go` in its wave.

**Interfaces:**
- Consumes: Task 4 identity, project 4 `devices`, Task 6 `OnCredentialGone`.
- Produces:
  - **One phone per child:** `DevicesPerChild` applies to `kind='phone'` only and becomes 1 for active phones; `devices.list` reply gains `kind`, `status`, `personId`, `pendingSince`. A redeem while an active phone exists creates a `pending` device and a `link` card in the child's direct conversation (via `Core`); `POST /api/fam/card/{id}/decide` for `link` cards (admin, VPS-local, no PC needed): **approve** = one transaction (activate new, revoke old, `OnCredentialGone(old)`), then `Notify` `device.linked` and `device.revoked`; **reject** revokes the pending device. Pending devices are not authenticated (Task 4) and see "Menunggu persetujuan"; pending older than 7 days expires (hourly sweep).
  - **Admin-created link:** `POST /api/vps/link/admin-create {childSid}` (admin session + CSRF Origin; works with the PC off using the mirrored `children` table) → `{url, code, expiresAt}` with a 10-minute life through the same token/code machinery; counts toward 5 per hour.
  - **PC sessions:** RPC `fam.session.create {childSid, childName}` (PC→VPS) → `{url: https://<origin>/pc#<token>, expiresAt}` (token 20 random bytes hashed, 60 s, single use, one open token per child); `POST /api/vps/pcsession/redeem {token}` → device row `kind='pc'`, `expires_at = now+12h`, name from the RPC, `__Host-pc_device` cookie, redirect target `/chat` or `/chat#/ask`; `pc` devices are excluded from the phone cap, from "linked phone", and are labelled in `devices.list`; expired `pc` devices are rejected by `Identify` and swept daily; rate limit 10 per 10 minutes per IP.
  - **PIN:** `POST /api/chat/pin/set {personId, pin}` (admin; 4–6 digits; `argon2id` with per-row salt into `chat_person_pref`), `POST /api/chat/pin/clear`, `POST /api/chat/pin/unlock {pin}` (child; sets `__Host-pc_unlock`, 30 min idle), `POST /api/chat/pin/reset-lock` (admin). 5 wrong tries lock that person for 15 minutes across all devices. When a PIN is set, `Authenticate` returns `needsPin` and every child chat/ask route answers `423 pin_required` until unlocked (the page shows the keypad). PIN is never logged.

- [ ] **Step 1: Write the failing tests** (`internal/family/links_test.go`, `pcsession_test.go`, `pin_test.go`, plus updated `devices_test.go`):

```go
func TestFirstPhoneLinksSecondIsPendingWithCard(t *testing.T)
func TestApproveActivatesNewAndRevokesOldInOneTransaction(t *testing.T)   // fault injection between the two → neither happens
func TestRejectKeepsOldPhone(t *testing.T)
func TestPendingNeverAuthenticatesAndExpiresAfterSevenDays(t *testing.T)
func TestApproveNotifiesPCBothWays(t *testing.T)                          // device.linked then device.revoked on the fake tunnel
func TestApproveWorksWithPCOffline(t *testing.T)
func TestAdminCreateLinkForLoggedOffChild(t *testing.T)                   // PC offline, children mirror → url+code; child redeems with the code; 10 min expiry; counts toward 5/hour; child session → 403
func TestPCSessionTokenSingleUse60Seconds(t *testing.T)                   // 20 goroutines redeem → 1 success; 61 s → fail; fragment-only URL
func TestPCSessionDeviceDoesNotCountAsPhone(t *testing.T)
func TestPCSessionExpiresAfterTwelveHours(t *testing.T)
func TestPCSessionCreateOnlyOverTunnelWithPCSecret(t *testing.T)          // HTTP call without the tunnel → 404
func TestPinSetValidationAndHashing(t *testing.T)                         // 3 digits → 400; 7 → 400; plaintext never in DB bytes
func TestPinLockAfterFiveWrongAcrossDevices(t *testing.T)
func TestPinGatesChildRoutesButNotAdmin(t *testing.T)
func TestUnlockCookieIdleExpiry(t *testing.T)
func TestRevokeClosesPushAndSockets(t *testing.T)                         // OnCredentialGone fired
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS.** **Commit** `feat(server): one phone per child with approval, admin-made links, PC sessions and an optional PIN`

### Task 13: Agent opens chat with a Windows-session identity (.NET + WPF)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 12 `fam.session.create`, Task 7 unread counts, project 4 `LinkEndpoints.ResolveCallerSid`.
- Produces: `POST /api/agent/chat/open {to: "chat"|"ask"}` (loopback; caller from `ResolveCallerSid`; restricted users only, administrators and unknown accounts → 403 `chat.not_allowed`; tunnel down → 503 `vps.offline`; reads no name or SID from the body) → RPC `fam.session.create {childSid, childName}` → `{url}`; the Agent opens it with `msedge --app=<url>` when Edge is found, else `ShellExecute` (`ServiceUrl.OpenChat(to)`); `GET /api/agent/chat/unread` (count for the caller, from Task 7's store). Agent tray and widget: "Obrolan" and "Permintaan" items (the latter replaces `agent.tray.request`'s old `OpenRequestPage` target when the PC is paired and connected, else the LAN page), a gold dot on the tray icon and widget when unread > 0, shown in the menu as a count. Strings `agent.chat.*`.

- [ ] **Step 1: Write the failing tests** (`Phase5/PcSessionChecks.cs`):

```csharp
Debug.Assert(OpenAs(kakakSid).RpcArgs.ChildSid == kakakSid, "Token is for the TCP owner's SID");
Debug.Assert(OpenAs(kakakSid, body: """{"username":"Adik","sid":"S-1-5-21-9"}""").RpcArgs.ChildSid == kakakSid, "Body names are ignored");
Debug.Assert(OpenAs(adminSid).Status == 403 && OpenAs(unknownSid).Status == 403, "Admin and unknown refused");
Debug.Assert(OpenAs(kakakSid, tunnel: down).Status == 503, "Needs the VPS");
Debug.Assert(OpenFromNonLoopback().Status == 403, "Loopback only");
Debug.Assert(ReturnedUrl.Contains("#") && !ReturnedUrl.Contains("?"), "Token in the fragment");
Debug.Assert(UnreadForCaller(kakakSid) == 3 && UnreadForCaller(adikSid) == 0, "Unread per caller");
Debug.Assert(EdgeCommandLine(url) == $"--app={url}", "Edge app mode, falls back to the default browser when missing");
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4:** UiSmoke renders the new tray/widget states; open the PNG. **Step 5: Gates → PASS.** **Commit** `feat(agent): open chat and requests from the PC with the Windows session as identity`

### Task 14: PC web: drop the picker, link settings, fifth tab (.NET + wwwroot)

**Files:** per the File Map. This task is the only editor of `RequestState.cs`, `PortalUser.cs`, `request.js`, `settings.js` in its wave.

**Interfaces:**
- Produces: `RequestState.ResolveRequestUser`: tunnel identity unchanged; otherwise a **loopback** caller resolves by `TcpOwner` SID (restricted users only), a non-loopback caller with no identity gets `username: null` and **no list of names**; the admin's `?user=` testing mode applies only with a valid admin session. `PortalUser.Resolve` loses the console-user guess and the `?user=` path for non-admins. `request.js`: the "Saya:" chip row and its storage key are removed; a new "not identified" state shows how to link (VPS paired) or "buka dari PC"; when `viaVps` and chat is on (`GET /api/request/state` field `chatUrl`) the page links to chat. `ServiceUrl.OpenRequestPage` stops sending `?user=`. Settings (Pengaturan): per child "Hubungkan HP": mode Required / Remind / Off, free minutes, cover idle minutes (`GET/POST /api/admin/settings` additive fields `linkModes`, `linkFreeMinutes`, `linkCoverIdleMinutes`), plus the `chat_enabled` toggle and `dayoff_template` forwarded to the VPS by RPC when connected. The admin shell's fifth nav slot "Obrolan" links to `/chat` when the page is served through the VPS and shows an explanatory sheet on the LAN.
- i18n keys `admin.settings.link.*`, `admin.nav.chat`, `request.unidentified.*` in both languages.
- For Task 19: `GET/POST /api/admin/settings` carries `vpsAlertMinutes` (0–120, default 5) with a number field under "Hubungkan VPS" in Pengaturan, and `home.js` shows a one-line strip "VPS tidak terjangkau sejak HH:mm" when `dashboard.vpsOutage` is present (keys `admin.settings.vps_alert.*`, `admin.home.vps_outage`).

- [ ] **Step 1: Write the failing tests** (`Phase5/PortalIdentityChecks.cs` and an updated `PortalUser` check; node tests under `tests/web/`):

```csharp
Debug.Assert(LanPhoneNoIdentity.StateUsername is null && LanPhoneNoIdentity.AvailableUsers.Count == 0, "No names for an unidentified LAN phone");
Debug.Assert(LoopbackFromKakaksSession.Username == "Kakak", "PC identity from TCP owner");
Debug.Assert(LoopbackFromKakaksSessionWithQueryUserAdik.Username == "Kakak", "?user= ignored");
Debug.Assert(AdminSessionWithQueryUser.IsAdminTesting, "Admin testing kept");
Debug.Assert(SettingsRoundTripsLinkModes() && DefaultIsRequired(), "Link settings");
```
```js
// tests/web/portal-mode.test.mjs: portalMode() no longer returns 'lan-picker' (value removed); 'unidentified' exists.
```
  Plus guards: no `pc.me` and no "Saya" key remain in `request.js`/i18n; i18n parity.

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS** (build, tests, JS gates). Check at 390 px width with long child names (40 characters) and 0 / 5 children. **Commit** `feat(web): identify the portal user from the Windows session, set the phone link per child`

### Task 15: Generic chat UI (JS, core)

**Files:** per the File Map. Everything is plain ES modules; no framework; no `innerHTML`.

**Interfaces:**
- Consumes: Task 3 (`imagepack`, `install`, `sw`), Tasks 4/5/10 APIs.
- Produces: `chat.html` (one page for every role), modules `api.js` (REST + CSRF), `socket.js` (reconnect with backoff 1 s → 30 s jitter, `after=` sync on every connect and on `visibilitychange`, 10 s polling fallback when the socket cannot open, `focus` frames), `store.js` (conversations, messages, unread, optimistic send keyed by `clientId` with retry), `views/{list,thread,composer,image-viewer,settings}.js`, date separators, grouping of consecutive messages, reply quote, "Dibaca"/"Dibaca n/m" ticks, tombstones, "Pesan tidak tersedia" placeholder, emoji by the system keyboard (no picker), image attach through `imagepack.pack` with progress and retry, long-press/menu for reply and delete, unread badges and `navigator.setAppBadge`, the install banner and prompt button from `install.js`, the push opt-in sheet (permission asked from a button, `hidePreview` switch), the fixed line "Orang tua dapat membaca semua obrolan." when the conversation has an admin observer or participant (generic: shown when any member has role `admin` and the viewer's role is not `admin`), hooks for kind renderers `registerKindRenderer(kind, fn)` (the family UI registers `card` and `system`). Deep links `#/c/<id>`, `#/ask` (family hook). The **offline outbox** from Task 3 is wired in: `store.js` enqueues every send (text, image, ask through the family hook) before any network call and renders it at once with a clock icon (`state: pending`), a tick on `ack`, and "Gagal terkirim" with Coba lagi / Hapus on `failed`; flush triggers are socket `ready`, `online`, `visibilitychange` and a 30 s timer while visible; images go through `imagepack` first and are stored as blobs in the outbox; a 401 with `device_revoked`, logout and the PIN lock call `outbox.clear()`. Strings in `assets/i18n/{id,en}.json` (`chat.*`, `chat.outbox.*`).

- [ ] **Step 1: Write the failing tests** (`tests/web/`, node, DOM-free pure modules):

```js
// store.test.mjs: optimistic send appears once and is replaced by the ack (same clientId); a failed send stays with a retry state; duplicate `msg` frames do not double; reconnect `after=` merges in order; read marks never move back.
// outbox-ui.test.mjs: offline send shows a clock item at the right place; reconnect flushes in order; the ack replaces the item without a second bubble; an offline ask shows one pending card that becomes the real card; failed item offers retry and delete; logout and revoke clear the outbox; items survive a reload (fake IndexedDB).
// grouping.test.mjs: date separators and sender grouping across midnight (Asia/Jakarta), 120-message paging cursor.
// ticks.test.mjs: direct/group receipt text for 0..N readers, observers excluded.
// socket.test.mjs: backoff sequence, polling fallback after 3 failed upgrades, no timers left after close().
// guards (GuardChecks5 later): no innerHTML, no confirm/alert, i18n parity, controls ≥ 40 px (css check), no forbidden CSS.
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS**; open the page against a locally built server (`PCS_TLS_MODE=dev`, scratch data dir) in the Orca browser at 390 px and desktop, in both languages and both themes; worst case with `break-ui` data (40-character names, 2000-character message, 5 children, 0 messages, 300 messages). **Commit** `feat(chat-ui): add the chat pages, socket client, receipts, images and install prompts`

### Task 16: Family UI (JS, family)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 15 `registerKindRenderer`, Task 9/11/12 APIs.
- Produces: `card` renderer (title, asked minutes/date/window, reason, state chip; admin buttons "Setujui", "Sebagian" (opens minutes/time sheet), "Tolak" (quick reason sheet reusing the decline presets, free text ≤ 200), disabled with "PC mati" when `pcOnline` is false and the reason line, link-approval card with phone name and "Ganti HP"), `system` renderer; child screen "Waktu & jadwal" (remaining time counting down locally only while `pcOnline` and `asOf` < 2 min, else "per HH:mm"; today's window; week list) and ask sheets ("Minta tambahan waktu", "Ubah jadwal", "Minta libur", "Minta giliran"; PC error codes translated through `error.*` keys; queued confirmation "Dikirim saat PC menyala"); admin "Anak-anak" panel (per child: active/locked state, who is on the PC, remaining time, quick actions +15/−15/Kunci/Pesan with a confirm sheet, "Buat tautan HP" showing QR (drawn client-side by the existing QR helper) and code with a 10-minute countdown); admin Settings: retention select with the live "akan menghapus X pesan dan Y foto" preview, storage bar (amber/red), quiet hours per child, PIN per child (set/clear/reset lock), admin display name, day-off template, `chat_enabled`; devices list with kind (phone / PC session) and "Cabut". Strings `assets/i18n/{id,en}.json` (`fam.*`, `error.*`).

- [ ] **Step 1: Write the failing tests** (`tests/web/family-*.test.mjs`):

```js
// cards.test.mjs: state → label/chip mapping for every card state; buttons shown per role and per pcOnline; partial sheet validates minutes ≤ asked (extension) and 1–480 (schedule).
// timeleft.test.mjs: countdown only when pcOnline and asOf < 120 s, else "per HH:mm"; never negative; day rollover.
// asks.test.mjs: payload builders for each ask kind; error code → i18n key.
// storage.test.mjs: level from free% (ok / amber <20 / red <10) and preview text.
// guards: parity, no innerHTML, no confirm/alert.
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS**; manual look at 390 px with the fake PC (`server/cmd/e2eclient`, extended to send `fam.snapshot` and `fam.card.upsert`): child view and admin view, both languages and themes, PC off. **Commit** `feat(family-ui): cards, time and schedule, asks, quick actions, storage and settings`

### Task 17: Routes, headers, install pages, cutover flag (Go, web)

**Files:** per the File Map.

**Interfaces:**
- Consumes: Tasks 3, 15, 16, 12.
- Produces: routes `GET /chat` (the app; `Cache-Control: no-store`), `GET /pc` (token page), `GET /manifest.webmanifest`, `GET /sw.js` (root path, `Cache-Control: no-cache`, `Service-Worker-Allowed: /`, `PRECACHE` filled with the hashed list of embedded `/v/assets/chat/*` and `/v/assets/fam/*` files at build time by a Go `init` that walks the embedded FS), `GET /v/assets/chat/*`, `/v/assets/fam/*`. `app.SecurityHeaders` becomes per-route: default unchanged; `/chat`, `/pc` and their assets add `img-src 'self' blob: data:`, `connect-src 'self' wss://<domain>`, `worker-src 'self'`, `manifest-src 'self'`, `frame-ancestors 'none'`; `/api/chat/img/*` gets `default-src 'none'; sandbox`. `/` routing in `tunnel/proxy.go`: admin → `/chat`, linked child (phone or pc) → `/chat`, anon → `/v/unlinked.html`; when `chat_enabled` is off the P4 targets (`/admin`, `/request`) stay. `/request` (GET page) redirects to `/chat` when `chat_enabled`; its API routes keep forwarding. The unlinked page (`unlinked.html/js`): on iOS in a Safari tab it shows the Share → Add to Home Screen steps **before** the scan/code controls and explains linking continues inside the installed app; in standalone it shows the scanner and code field (existing); on Android after a successful link it shows "Pasang aplikasi" when a prompt was captured. Link success page shows the install button via `install.js`. `GET /healthz` keeps answering `ok` for the container `HEALTHCHECK`; `GET /healthz?deep=1` additionally runs `SELECT 1` and a small write-and-remove probe in `PCS_DATA_DIR` and answers 503 `unhealthy` with a code (`db`, `disk`) when either fails (no detail beyond the code); it is rate-limited to 30 a minute per IP and exposes nothing else. `server.go` wiring so the PC's loss of connection broadcasts `pcOnline=false` (Task 10 hook).

- [ ] **Step 1: Write the failing tests** (`web_test.go`, `app_test.go`, `proxy_test.go`):

```go
func TestSWAndManifestServedAtRootWithHeaders(t *testing.T)       // sw.js: no-cache, Service-Worker-Allowed; manifest content-type application/manifest+json
func TestPrecacheListMatchesEmbeddedAssets(t *testing.T)          // every entry exists; no /api, /auth, /ws entry
func TestChatPagesGetTheirCSPAndOthersKeepDefault(t *testing.T)   // /v/login.html still default-src 'self' only
func TestImageResponsesAreSandboxed(t *testing.T)
func TestRootRoutesByVisitorWithChatEnabled(t *testing.T)         // admin → /chat; child → /chat; anon → unlinked; flag off → /admin and /request
func TestRequestPageRedirectsToChatWhenEnabled(t *testing.T)      // API routes unchanged
func TestAdminNeverSeesChildPickerAndChildNeverGetsAdminRoutes(t *testing.T)
func TestHealthzDeepFailsOnBrokenDBOrReadOnlyVolume(t *testing.T)  // plain /healthz stays ok; deep → 503 with code db/disk; no paths or error text in the body
func TestAssetCopiesStillMatchPCTokens(t *testing.T)              // tokens.css/base.css equality test from P4 still passes
func TestUnlinkedPageShowsIOSStepsBeforeScannerInSafariTab(t *testing.T) // via a JS test of the page logic in tests/web
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement.** **Step 4: Gates → PASS** (Go gates, JS gates, linux CGO-off build; read `server/Dockerfile` and confirm no new file path breaks its `COPY . .`; **do not build the image**). **Commit** `feat(server): serve the chat PWA, set per-route headers and route visitors to chat`

### Task 18: End-to-end check, guards, docs and the owner's checklist

**Files:** per the File Map.

- [ ] **Step 1: Write `Phase5/EndToEndChecks.cs`:** when `go` is on the PATH, build `server/` into a scratch folder, start it with `PCS_TLS_MODE=dev`, `PCS_DOMAIN=localhost`, scratch `PCS_DATA_DIR`, pair a service host (scratch `PARENTAL_CONTROL_DATA_DIR`), then assert:

```csharp
Debug.Assert(PhoneWs(kakak).ReceivesReady() && PhoneWs(adik).Convs.Count == 2, "Each child sees the group and their own direct chat");
Debug.Assert(Send(kakak, direct, "halo").ReachesAdminNotAdik(), "Direct chat is private from siblings");
Debug.Assert(Admin.CanReadEveryConversation(), "Admin reads all");
Debug.Assert(UploadWebp(kakak).Ok && FetchAs(adik, imageOfKakakDirect).Status == 404, "Image membership");
StopTunnel(); Ask(kakak, extra_time, 30); Debug.Assert(CardState() == "queued", "Queued card");
StartTunnel(); Debug.Assert(Eventually(() => CardState() == "pending" && GraceRequestCount(kakak) == 1), "Applied once, same card");
Debug.Assert(AdminDecide(card, partial, 15).Ok && GrantedMinutes(kakak) == 15 && CardState() == "partial", "Partial approval end to end");
Debug.Assert(TelegramPathDecision_UpdatesCard(), "Decision elsewhere updates the card");
Debug.Assert(SecondPhone_PendingCard_ApproveRevokesOld(), "One phone per child");
Debug.Assert(UnlinkedRequiredChild_CapAndCover_ThenLink_Reopens(), "Mandatory link on the real service host with a fake clock");
Debug.Assert(Agent_ChatOpen_ReturnsPcSessionAndCookieWorks(), "PC identity from the Windows session (fake ResolveCallerSid)");
Debug.Assert(RetentionRun_DeletesOldKeepsRecent(), "Retention");
Debug.Assert(OutboxStyleRetry_SameClientIdPostsOnce(), "A retried message and a retried ask are created once");
Debug.Assert(StopVps_Wait6MinutesFakeClock_OneTelegramAlert_Restart_OneRecovery(), "VPS monitor end to end with a fake Telegram sender");
```

  The test prints "skipped: go not found" and passes when `go` is missing.
- [ ] **Step 2: Write `Phase5/GuardChecks5.cs`:** the core-boundary guard also runs here (parse the Go imports); the tunnel allow-list in `VpsProtocol.cs` still equals `proxy.go` and contains no `/chat`, `/ws` or `/api/fam`; the 14 call sites no longer call `ChildStatus.Total` for enforcement or child-facing numbers (grep list); no `innerHTML`/`confirm(`/`alert(` in changed JS; i18n parity for all four pairs; forbidden words absent; `server/` has no `pc.example.com` outside `deploy/` and tests; no logging calls with `body`/`endpoint`/`pin`/`token` arguments in `internal/chat`, `internal/push`, `internal/family` (regex over `log.` lines); `pcserver` has no new env literal outside `config`; the monitor sends exactly through `SendTextMessageAsync` and never logs the VPS URL's secret parts; `VpsHealthMonitor` is registered once; no `docker` string in any script or doc this project adds except the existing README sections.
- [ ] **Step 3: Update docs:** `README.md` (chat, mandatory link, PWA install per platform, what the VPS stores, retention, push, PC chat), `CONTEXT.md` and `GLOSSARY.md` (**Person**, **Conversation**, **Card**, **Snapshot**, **PC Session**, **Link Gate**, **Cover**, **Retention**, **Observer**), `server/deploy/README.md` (new env: `PCS_RETENTION_TIME`, `PCS_VAPID_SUBJECT`; Dokploy volume sizing; where the image folder is and that it is not backed up; disk-encryption advice; RAM expectations; how to rotate VAPID keys), `docs/superpowers/handoff/2026-12-10-project2-status.md` (project 5 row, links, "Project 5 — cek manual" copied from the checklist below).
- [ ] **Step 4: All gates (Go and .NET, JS, UiSmoke) → PASS. Commit** `test: guard project 5 rules, document chat and the phone link`
- [ ] **Step 5: Hand the manual checklist to the owner.** Do not tick it.

### Task 19: VPS health monitor on the PC (.NET)

**Files:** per the File Map.

**Interfaces:**
- Consumes: project 4 `TunnelWorker.Connected`, `SettingsRepository.KeyVpsUrl/IsVpsEnabled`, `TelegramBotService.SendTextMessageAsync` and `CheckConnectivityAsync`, the existing `pending_telegram_queue`; Task 17's `GET /healthz?deep=1` (until it is merged the monitor treats any 200 on `/healthz` as healthy).
- Produces: `VpsHealthMonitor : BackgroundService` (idle unless `vps_enabled`), with injectable `Func<DateTime> Now`, `Func<Task<bool>> Health` (default: `HttpClient` GET `<vps_url>/healthz?deep=1`, 5 s timeout, TLS validated like the pairing client, `PARENTAL_CONTROL_VPS_INSECURE` only for `localhost`), `Func<bool> TunnelUp`, `Func<Task<bool>> HasInternet` (default `TelegramBotService.CheckConnectivityAsync`), `Func<string, Task<bool>> SendTelegram`. Settings `vps_alert_minutes` (default 5; 0 = off) and `vps_outage_since` (ISO local time; empty when no outage), `vps_outage_alerted` (bool). Events `VPS_OUTAGE_ALERTED`, `VPS_RECOVERED`. State machine, one tick per 60 s: reachable = `TunnelUp() || await Health()`; no internet → pause (neither start nor end an outage); first unreachable tick sets `vps_outage_since`; at `now − since ≥ N minutes` and not yet alerted → send the alert once and set `alerted`; reachable again → if alerted send one recovery message with the duration, then clear both fields; if not alerted just clear. `/api/admin/dashboard` gets `vpsOutage: {since}` for the Beranda strip (field only; the strip is a one-line addition in `home.js` owned by Task 14). Messages in the `language_preset` language; no URL, token or secret in the text.

- [ ] **Step 1: Write the failing tests** (`Phase5/VpsMonitorChecks.cs`, fake clock and fakes for every injected function):

```csharp
Debug.Assert(Down(4min) && SentCount == 0, "Under the threshold: no alert");
Debug.Assert(Down(6min) && SentCount == 1 && Events("VPS_OUTAGE_ALERTED") == 1, "One alert after N minutes");
Debug.Assert(Down(60min) && SentCount == 1, "No spam during a long outage");
Debug.Assert(RecoverAfterAlert() && SentCount == 2 && LastMessage.Contains("menit"), "One recovery message with the length");
Debug.Assert(RecoverBeforeAlert() && SentCount == 0, "A short blip sends nothing");
Debug.Assert(TunnelUpButHealthFails() == Reachable && HealthOkButTunnelDown() == Reachable, "Either signal is enough");
Debug.Assert(NoInternet(10min) && SentCount == 0 && OutageSince == "", "PC offline is not blamed on the VPS");
Debug.Assert(RestartMidOutage_DoesNotAlertTwice() && RestartMidOutage_KeepsSince(), "State survives a service restart");
Debug.Assert(AlertMinutesZero_NoMessages(), "0 turns it off");
Debug.Assert(TelegramSendFailsThenRecovers_QueueDeliversOnce(), "Unsent alert uses pending_telegram_queue, no duplicates");
Debug.Assert(NotPaired_MonitorIdle(), "Idle without a VPS");
```

- [ ] **Step 2: Run → FAIL.** **Step 3: Implement**; register with `builder.Services.AddHostedService<VpsHealthMonitor>()` in `Program.cs`. **Step 4: Gates → PASS** (build, tests). **Commit** `feat(service): alert on Telegram when the VPS is unreachable for too long`

---

## Manual checklist for the user

Needs the VPS on Dokploy with the image built by GitHub Actions from `feat/project5-family-chat`, the PC running the new build (stop the installed service or run the build in console mode with a scratch `PARENTAL_CONTROL_DATA_DIR` and a free `PARENTAL_CONTROL_WEB_PORT`), an Android phone for the parent, a second Android phone as a child phone, a child Windows account, the Telegram bot, and ideally an iPhone. No Docker on this PC.

**Deploy and basics**
- [ ] D1. Merge or push the branch so GitHub Actions builds the image; in Dokploy redeploy. The log shows `pcserver started`; `https://<domain>/healthz` answers `ok`.
- [ ] D2. In Dokploy open the app's resource view: memory with the chat idle is under about 80 MB. Open the chat on both phones and send 20 messages: still under about 120 MB.
- [ ] D3. `https://<domain>/manifest.webmanifest` and `/sw.js` load; `/sw.js` answers with `Cache-Control: no-cache`.

**Chat**
- [ ] C1. Parent phone: sign in with the passkey; `/` opens the chat. The group "Keluarga" and one direct chat per child exist.
- [ ] C2. Child phone (linked in project 4): `/` opens the chat; the child sees the group and their own direct chat only.
- [ ] C3. Send text and emoji both ways; replies quote; "Dibaca" appears when the other side opens the thread; in the group it counts "n/m".
- [ ] C4. Send a photo from the child phone: it is compressed (check the size in the thread info, about 100–300 KB), shows a thumbnail, opens full size. A second child cannot open the image URL.
- [ ] C5. The line "Orang tua dapat membaca semua obrolan." is visible in the child's chats. The admin can open every child's direct chat.
- [ ] C6. Delete a message as admin (tombstone) and as a child within 15 minutes; after 15 minutes the child's delete is refused.
- [ ] C7. Turn the phone's Wi-Fi off and on, and put the app in the background for a minute: messages sent meanwhile arrive in order without duplicates.

**Push**
- [ ] P1. Parent phone: allow notifications from the chat's prompt. Lock the phone, send a message from the child phone: a notification shows the sender and the first words; tapping it opens the thread.
- [ ] P2. With the thread open and visible no push arrives; three quick messages while locked arrive as one "3 pesan baru".
- [ ] P3. Child quiet hours (21:30–06:30): an admin message at night makes no push; a request card to the admin still does.
- [ ] P4. "Sembunyikan isi" on a device hides the text in notifications.
- [ ] P5. (iPhone, if available) After Add to Home Screen, push works from the installed app only. Note the result; it is best effort.

**Install**
- [ ] I1. Android Chrome, normal tab: the banner "Pasang aplikasi" shows. Link a phone: right after linking the button opens the native install dialog in one tap. After install, the app is still linked and signed in.
- [ ] I2. (iPhone) In Safari, the unlinked page shows the Add to Home Screen steps before the scan control; after installing, open the app from the home screen, scan the QR or type the 6-digit code: linked inside the app.
- [ ] I3. Airplane mode: the app shell opens with "Tidak ada koneksi"; no chat data or API response is shown from a cache (check in DevTools → Application → Cache Storage: only shell files).

**Parental features**
- [ ] R1. Child phone: "Waktu & jadwal" shows remaining time counting down while the PC is on; turn the PC off: it changes to "per HH:mm".
- [ ] R2. Child asks for +30 minutes: a card reaches the parent (push too). Approve partially with 15: the child gets +15 and both sides show "Disetujui sebagian". The same decision made from Telegram updates the card.
- [ ] R3. With the PC off, the child asks: the card says "Dikirim saat PC menyala". Start the PC: within a minute it becomes a normal pending card, once.
- [ ] R4. Reject with a quick reason: the child sees the reason. "Minta libur" produces a day-off card; approving it creates the schedule exception for that date.
- [ ] R5. Turn request between siblings: refuse on the PC (or wait 5 minutes): a turn card appears for the parent; approving it moves the turn.
- [ ] R6. Quick actions: +15, −15, lock, pop-up message each work and leave a line in the child's chat; with the PC off the buttons are disabled with "PC mati".
- [ ] R7. The admin's child panel shows who is using the PC now.

**Mandatory phone link**
- [ ] M1. A child without a linked phone (mode Required): after sign-in the "Hubungkan HP" window opens by itself, without "Nanti". Time spent on it does not reduce the day's quota.
- [ ] M2. After 15 minutes of use the full-screen QR appears; leave it alone for 3 minutes: the child is logged off. Pull the Agent's process from Task Manager while it shows: the screen locks within a minute.
- [ ] M3. Scan the QR with the child phone while the cover shows: it closes at once and the rest of the day's quota is available.
- [ ] M4. Mode Remind: the window has "Nanti" and does not return until tomorrow. Mode Off: nothing opens.
- [ ] M5. Unplug the PC's network while a Required child is over 15 minutes: the cap lifts and the Beranda shows the event "Batas HP dilewati untuk <anak>: VPS tidak terjangkau". Plug it back in: the cover returns if the phone is still unlinked.
- [ ] M6. Link a second phone for the same child: it waits for approval with a card; approve: the new phone works and the old one is signed out; reject: the old one keeps working.
- [ ] M7. Admin page → child → "Buat tautan HP" for a child who is logged off: QR and code appear, work once within 10 minutes.
- [ ] M8. Set a PIN for a child: the phone asks for it after being idle 30 minutes; 5 wrong tries lock it for 15 minutes.

**Offline outbox**
- [ ] O1. Child phone in airplane mode: type two messages and one request for extra time. Each shows a clock icon; the request shows as waiting. Turn airplane mode off: they arrive in order, once each, the clocks become ticks, and the parent gets one request card.
- [ ] O2. Repeat while killing the connection exactly when sending (toggle the network fast several times): no duplicate message and no duplicate request card.
- [ ] O3. Type a message offline, then sign out (or have the parent revoke the phone): the outbox is cleared and nothing is sent later.
- [ ] O4. Leave an offline request pending for more than 24 hours: it is dropped with a notice instead of being sent.

**VPS monitor**
- [ ] V1. In Dokploy stop the app for 3 minutes, start it: no Telegram message. Stop it for 7 minutes: exactly one "VPS tidak terjangkau" message at about 5 minutes; start it: exactly one recovery message with the length.
- [ ] V2. Restart the PC service during an outage: still one alert in total. Unplug the PC's network for 10 minutes while the VPS is fine: no VPS alert.
- [ ] V3. Dokploy restarts a crashed container by itself (stop the process inside the container): the tunnel reconnects and, if it was short, no alert.
- [ ] V4. Set the alert minutes to 0 in Settings: no message for a test outage.

**PC**
- [ ] A1. As the child on the PC: Agent tray/widget "Obrolan" opens the chat in a Windows app-style window with no name picker; history matches the phone; a message from the parent shows a dot on the tray icon.
- [ ] A2. "Permintaan" opens the ask sheet. A sibling signed in on the same PC (another Windows session) gets their own identity, never the first child's.
- [ ] A3. The old LAN `/request` page has no "Saya:" picker; from a LAN phone with no link it explains how to link.

**Retention and disk**
- [ ] T1. Settings shows the disk bar and the chat's size. Choosing 1 month shows "akan menghapus X pesan dan Y foto" before saving.
- [ ] T2. Run the retention now with a short period on test data: old messages and photos disappear, recent ones stay; the folder size drops.
- [ ] T3. `pcserver backup` still works; a restored backup keeps push subscriptions valid (same VAPID keys).

**Security**
- [ ] S1. `curl https://<domain>/api/chat/msgs?conv=1` without a cookie is 401. `curl https://<domain>/api/agent/status` is still 404.
- [ ] S2. From a child session, try the other child's direct conversation id in the URL: 404.
- [ ] S3. Open `wss://<domain>/ws/chat` from a page on another origin: refused.
- [ ] S4. Telegram still delivers every alert as before.
