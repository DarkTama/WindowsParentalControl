# Project 2b: Web Admin Redesign Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the single-page web admin with the phone-first structure from the mockup: 4 tabs, a child card per child, a schedule editor page, a screen view and bottom sheets.

**Architecture:** `admin/index.html` becomes an empty shell. A hash router in `js/admin/main.js` mounts one ES module per tab into `<main>`, all reading one polled dashboard store. The request card and the decline and message sheets live in `js/components/` and depend only on i18n. The service gains a few additive fields and rules in `Core` (tested by the self-check runner) so the new screens have the data they show.

**Tech Stack:** .NET 8 (net8.0-windows), ASP.NET Core minimal API, plain HTML/CSS/ES modules (no Node build). Node is used only to syntax-check modules.

**Spec:** `docs/superpowers/specs/2026-12-10-project2-ui-redesign-design.md` (section 4, States, Verification). Also `docs/superpowers/handoff/2026-12-10-project2-status.md` sections 6 and 7, whose decisions are final. Mockup: https://claude.ai/artifact/J9n8A5d1gU1P1n8MUxLPH7 (boards `Main`, `AdminDesktop`, `ScheduleEditor`, `Sheets`, `States`, `Login` under `project/*.dc.html`). The mockup is the layout reference; where it disagrees with this plan, this plan wins.

## Global Constraints

- Branch: `feat/project2b-web-admin`, based on `feat/project2a-foundation`.
- Commit messages carry **no** `Co-Authored-By` or other attribution lines.
- Tests: add to `tests/ParentalControl.Tests/Program.cs` (existing `Debug.Assert` runner, inside the `try` block before "Cleanup test user"). Run: `dotnet run --project tests/ParentalControl.Tests -c Debug`. Expect all `✅` lines and exit 0. The `UpdateService CheckForUpdatesAsync` assertion can fail with GitHub "Forbidden"; rerun once.
- Build: `dotnet build ParentalControl.slnx -c Debug` → 0 errors.
- JS syntax gate (every task that touches JS): `for f in $(git ls-files -co --exclude-standard 'src/ParentalControl.Service/wwwroot/js/*.js'); do node --check "$f" || echo "FAIL $f"; done` → no `FAIL`.
- Code identifiers, DB columns and existing API fields keep their names. API changes are additive.
- Colours only through the vars in `css/tokens.css`. No hex values anywhere else in `wwwroot`. Tints use `color-mix()` of two vars.
- Banned in `wwwroot`: `gradient`, `backdrop-filter`, `drop-shadow`, `transition: all`, `transition-all`. No CSS block combines `var(--raised)` with `var(--fg-muted)`. No looping animation (`infinite`).
- Gold (`--accent`) only for primary CTA fills, selected state and `:focus-visible` rings.
- Remaining time and charts use `--info`. `--warning` when remaining ≤ 10 minutes.
- Motion: press `scale(.97)` 160 ms `var(--ease-out)`; theme fade 200 ms; hover only under `(hover: hover) and (pointer: fine)`; under `prefers-reduced-motion: reduce` opacity only, no transforms.
- Every visible string is a key in both `i18n/id.json` and `i18n/en.json`. Keys are written literally (never built with a template string). The words grace, bonus and extension never appear in them; the term is "tambahan waktu" / "extra time".
- Data from the server (names, window titles, reasons) is inserted as text nodes. No `innerHTML` in `js/admin/` or `js/components/`.
- No `alert()`, `confirm()` or `prompt()`. Confirmations are sheets, results are toasts.
- Every control that calls the service carries the `data-needs-pc` attribute.
- Storage keys stay `pc.theme` and `pc.lang`, wrapped in try/catch.
- Touch targets ≥ 44 px high (≥ 40 px for chips and the time-step buttons, as in the mockup). Inputs use `font-size: 16px` or larger.
- The old `js/admin.js` is deleted in Task 3. Port behaviour from `git show feat/project2a-foundation:src/ParentalControl.Service/wwwroot/js/admin.js`.
- Skills are in `~/.agents/skills` (`ui-ux-pro-max`, `emil-design-eng`, `mobile-native`, `break-ui`); `dataviz` is the bundled Claude skill. Tasks name the ones to load. A skill never overrides these constraints.

## Review Focus

- The 10 s poll lands while the parent is typing in a sheet, the schedule editor or a settings field → nothing typed is lost and focus stays. Tasks 3, 7, 9.
- A request already decided in Telegram, then tapped on the web → no second grant; the parent sees "already decided" and the card goes away. Test in Task 1.
- A child with no limit configured, or offline, or with two sessions → the card says "no limit set" rather than a warning-coloured 0, and Kunci is disabled without a session. Test in Task 2.
- A custom day with start ≥ end or blank minutes → Save is blocked with a message naming the day. `POST /api/admin/schedule` silently skips such days and still returns success. Check in Task 7.
- The phone leaves the home network (requests hang, not fail) → offline state within about 8 s; a double tap on +30 sends once. Task 3.

## File Map

```
src/ParentalControl.Core/Models/LockDelay.cs, SettingsInput.cs          T1
src/ParentalControl.Core/Services/RequestDecision.cs                    T1
src/ParentalControl.Core/Models/ChildStatus.cs, EventFeed.cs            T2
src/ParentalControl.Service/wwwroot/
  admin/index.html, css/admin.css                                       T3
  js/admin/{main,api,store,ui}.js, js/components/{dom,sheet}.js         T3
  i18n/{id,en}.json                                                     T3 (T11 removes unused)
  js/components/{request-card,decline-sheet,message-sheet}.js, css/components.css   T4
  js/admin/tabs/{home,lock-sheet}.js, css/admin/home.css                T5
  js/admin/tabs/screen.js, css/admin/screen.css                         T6
  js/admin/tabs/{schedule,schedule-editor}.js, js/admin/schedule-model.js, css/admin/schedule.css   T7
  js/admin/tabs/activity.js, css/admin/activity.css                     T8
  js/admin/tabs/settings.js, css/admin/settings.css                     T9
  admin/login.html, js/login.js                                         T10
```

## Waves

| Wave | Runs in parallel | Why it is safe | Suggested model |
|---|---|---|---|
| 1 | Lane A: T1 then T2 · Lane B: T3 | Lane A owns C# and tests; lane B owns `wwwroot` only | Sonnet |
| 2 | T4, T5, T6, T7, T8, T9, T10 | Disjoint files (table above). T3 creates every stub and every i18n key. Only T4 edits `Program.cs` | Sonnet for T5, T7; Haiku for the rest |
| 3 | T11, then T12 | Touch files across the tree | Sonnet |

Merge each wave into `feat/project2b-web-admin` and rerun the gates before starting the next. T5 is only clickable end to end once T4 is merged.

---

### Task 1: Action endpoints (lock delay, request decisions, moved settings)

**Files:**
- Create: `src/ParentalControl.Core/Models/LockDelay.cs`, `src/ParentalControl.Core/Models/SettingsInput.cs`, `src/ParentalControl.Core/Services/RequestDecision.cs`
- Modify: `src/ParentalControl.Core/Data/GraceRequestRepository.cs`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs` (`lock-session` ~846, `resolve-request` ~950, `settings` ~1396)
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Produces (C#):
  - `static int LockDelay.Normalize(int? seconds)`: null → 15, ≤ 0 → 0, 1–4 → 5, > 60 → 60.
  - `static bool SettingsInput.TryNormalizeAlertIntervals(string? raw, out string normalized)`: comma-separated whole minutes 1–1440; result is distinct, descending, joined with `,`; blank is valid and means "no warnings".
  - `static bool SettingsInput.IsValidMaxDailyRequests(int value)`: 0–100 (0 disables requests).
  - `static bool GraceRequestRepository.TryResolve(int requestId, string status, string? declineReason = null)`: updates only `WHERE status = 'PENDING'`, returns whether a row changed.
  - `enum RequestOutcome { NotFound, Invalid, AlreadyResolved, Approved, ScheduleApproved, Declined }`
  - `record RequestDecisionResult(RequestOutcome Outcome, GraceRequest? Request, string UntilText = "")`
  - `static RequestDecisionResult RequestDecision.Apply(int requestId, bool approve, int minutes, string? reason, DateTime now)`
- Produces (HTTP, used by Tasks 4, 5, 9):
  - `POST /api/admin/lock-session` `{sessionId, seconds}`. `seconds: 0` locks at once with no popup. (Today's page sends `delaySeconds`, which the server ignores.)
  - `POST /api/admin/resolve-request` `{requestId, action: "approve"|"decline", minutes?, reason?}` → 200, 400, 404, or 409 `{error, status}` when already decided.
  - `GET /api/admin/settings` gains `alertIntervals: string`, `maxDailyRequests: number`. `POST` accepts both (and the existing four), each optional.

- [ ] **Step 1: Write the failing tests**

```csharp
// Lock delay
Debug.Assert(LockDelay.Normalize(null) == 15 && LockDelay.Normalize(0) == 0 && LockDelay.Normalize(-1) == 0, "Delay default and immediate");
Debug.Assert(LockDelay.Normalize(3) == 5 && LockDelay.Normalize(30) == 30 && LockDelay.Normalize(600) == 60, "Delay clamp");
Console.WriteLine("✅ Lock Delay Passed.");

// Moved settings
Debug.Assert(SettingsInput.TryNormalizeAlertIntervals(" 1, 15,5,5 ", out var iv) && iv == "15,5,1", $"Intervals normalised: {iv}");
Debug.Assert(SettingsInput.TryNormalizeAlertIntervals("", out var ivEmpty) && ivEmpty == "", "Blank disables warnings");
foreach (var bad in new[] { "abc", "15,0", "-5", "1441", "5;1" })
    Debug.Assert(!SettingsInput.TryNormalizeAlertIntervals(bad, out _), $"Should reject {bad}");
Debug.Assert(SettingsInput.IsValidMaxDailyRequests(0) && SettingsInput.IsValidMaxDailyRequests(100) && !SettingsInput.IsValidMaxDailyRequests(-1) && !SettingsInput.IsValidMaxDailyRequests(101), "Request limit range");
Console.WriteLine("✅ Moved Settings Validation Passed.");

// Request decisions
var decNow = DateTime.Now;
var decReq = GraceRequestRepository.Create(user.Id, today, 30, "decide me");
var bonusBefore = UsageRepository.GetUsage(user.Id, today)?.BonusMinutes ?? 0;
Debug.Assert(RequestDecision.Apply(decReq.Id, true, 15, null, decNow).Outcome == RequestOutcome.Approved, "Approve with fewer minutes");
Debug.Assert(RequestDecision.Apply(decReq.Id, true, 15, null, decNow).Outcome == RequestOutcome.AlreadyResolved, "Second approve refused");
Debug.Assert((UsageRepository.GetUsage(user.Id, today)?.BonusMinutes ?? 0) == bonusBefore + 15, "Granted exactly once");
var decNo = GraceRequestRepository.Create(user.Id, today, 30, "no");
Debug.Assert(RequestDecision.Apply(decNo.Id, false, 0, "  Sudah waktunya tidur/istirahat.  ", decNow).Outcome == RequestOutcome.Declined, "Decline");
Debug.Assert(GraceRequestRepository.GetById(decNo.Id)!.DeclineReason == "Sudah waktunya tidur/istirahat.", "Reason stored trimmed");
var decPlain = GraceRequestRepository.Create(user.Id, today, 30, "no reason");
RequestDecision.Apply(decPlain.Id, false, 0, "   ", decNow);
Debug.Assert(GraceRequestRepository.GetById(decPlain.Id)!.DeclineReason == null, "Blank reason stored as null");
var decBad = GraceRequestRepository.Create(user.Id, today, 30, "bad minutes");
Debug.Assert(RequestDecision.Apply(decBad.Id, true, 0, null, decNow).Outcome == RequestOutcome.Invalid && GraceRequestRepository.GetById(decBad.Id)!.Status == "PENDING", "0 minutes refused, still pending");
var decDate = today.AddDays(3);
var decSched = GraceRequestRepository.CreateScheduleChange(user.Id, today, decDate, 180, new TimeOnly(9, 0), new TimeOnly(20, 0), "holiday");
var bonusPreSched = UsageRepository.GetUsage(user.Id, today)?.BonusMinutes ?? 0;
Debug.Assert(RequestDecision.Apply(decSched.Id, true, 180, null, decNow).Outcome == RequestOutcome.ScheduleApproved, "Schedule change approved");
var decExc = ScheduleExceptionRepository.GetForDate(user.Id, decDate)!;
Debug.Assert(decExc.DailyMinutes == 180 && decExc.ScheduleEnd == new TimeOnly(20, 0), "Becomes a one-day exception");
Debug.Assert((UsageRepository.GetUsage(user.Id, today)?.BonusMinutes ?? 0) == bonusPreSched, "No time added today");
ScheduleExceptionRepository.DeleteForUserAndDate(user.Id, decDate);
Debug.Assert(RequestDecision.Apply(999999, true, 15, null, decNow).Outcome == RequestOutcome.NotFound, "Unknown id");
Console.WriteLine("✅ Request Decision Passed.");
```

- [ ] **Step 2: Run, expect a compile failure** (`LockDelay` not found).
- [ ] **Step 3: Implement the Core types.**
  - `Apply` rules, in order: unknown id → `NotFound`; extension approve with minutes outside 1–1440 → `Invalid`; `TryResolve` false → `AlreadyResolved`; only then grant.
  - Extension approve: same grant rule as the current handler (`BonusGrant.Grant` when `req.Date` is today, else `UsageRepository.AddBonusMinutes`), returning `UntilText`.
  - `RequestType == "schedule_change"` approve: upsert a `ScheduleException` with the same defaults as `TelegramBotService`'s `app_exc` branch (`TargetDate ?? Date`, 08:00, 21:00, 120). `minutes` is ignored.
  - Decline: reason trimmed, cut to 200 characters, blank → null.
- [ ] **Step 4: Wire the handlers.**
  - `lock-session`: `seconds = LockDelay.Normalize(...)`. For 0, call `SessionManager.LockSession` and `_sessionTracker.OnSessionLock` immediately and send no popup.
  - `resolve-request`: call `Apply`, map outcomes to the status codes above. Keep the existing approve event text and child popup. For `ScheduleApproved` reuse the event and popup text of `app_exc`. For `Declined`: event `Web Admin declined Request #{id}` plus `: {reason}` when present, and when the child has an active session send the same popup Telegram sends (title `Parental Control — Permintaan Ditolak`, body `Permintaan Anda ditolak: "{reason}"`, or `Permintaan tambahan waktu layar Anda ditolak oleh administrator.` without a reason).
  - `settings` POST: parse and validate every supplied field **before** writing any; invalid → 400 `{error}` and nothing changes.
- [ ] **Step 5: Run tests and build, expect PASS / 0 errors.**
- [ ] **Step 6: Commit** `feat(api): lock delay, request decisions and moved settings for the web admin`

### Task 2: Dashboard read model, asset caching, route check

**Files:**
- Create: `src/ParentalControl.Core/Models/ChildStatus.cs`, `src/ParentalControl.Core/Models/EventFeed.cs`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs` (`UseStaticFiles` ~47, `dashboard` ~660)
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Produces:
  - `record ChildStatus(bool HasLimit, int RemainingMinutes, int UsedMinutes, int TotalAllowed)` with `static ChildStatus Compute(LimitConfig? limit, UsageRecord? usage)` (same arithmetic as the current session loop).
  - `static string EventFeed.Kind(EventType type, string details)`.
  - `GET /api/admin/dashboard` additions:
    - `children[]` (every restricted user, ordered by username): `{userId, username, hasLimit, remainingMinutes, usedMinutes, totalAllowed, windowStart: "HH:mm"|null, windowEnd: "HH:mm"|null, session: {sessionId, isLocked, currentApp, isAppLive}|null, lastSeen: "HH:mm"|null}`. The window is today's effective limit. With several sessions pick an unlocked one. `lastSeen` is today's latest `LOGOUT`/`FORCED_LOGOUT`, only when `session` is null.
    - `events[]`: the 8 newest from the last 24 h, `{time: "HH:mm", date: "yyyy-MM-dd", username: string|null, kind}`. `SYSTEM` events have `username: null`.
    - `requests[]` gains `userId, requestType, targetDate, requestedStart, requestedEnd`; the limit rises from 10 to 50 so pending ones are not pushed out.

- [ ] **Step 1: Write the failing tests**

```csharp
var csNone = ChildStatus.Compute(null, null);
Debug.Assert(!csNone.HasLimit && csNone.TotalAllowed == 0 && csNone.RemainingMinutes == 0, "No limit configured");
var csLim = new LimitConfig { UserId = 1, DailyMinutes = 120, ScheduleStart = new TimeOnly(8, 0), ScheduleEnd = new TimeOnly(17, 0) };
var csOver = ChildStatus.Compute(csLim, new UsageRecord { MinutesUsed = 200, BonusMinutes = 30 });
Debug.Assert(csOver.HasLimit && csOver.TotalAllowed == 150 && csOver.UsedMinutes == 200 && csOver.RemainingMinutes == 0, "Never negative");
foreach (var (type, details, kind) in new[] {
    (EventType.LOGIN, "", "login"),
    (EventType.LOGIN, "Web Admin granted +30m bonus", "granted"),
    (EventType.LOGIN, "Admin menambahkan +15m via Telegram", "granted"),
    (EventType.LOGIN, "Admin granted +15m bonus time", "granted"),
    (EventType.LOGIN, "Web Admin approved Request #3 (+30m)", "approved"),
    (EventType.LOGIN, "Grace granted: +30m by Admin (Request #3)", "approved"),
    (EventType.LOGIN, "Schedule exception approved for 2026-12-12: 180m", "approved"),
    (EventType.LOGIN, "Permanent schedule approved for Friday: 180m", "approved"),
    (EventType.LOGIN_DENIED, "Web Admin declined Request #3", "declined"),
    (EventType.LOGIN_DENIED, "Grace declined by parent: x (Request #3)", "declined"),
    (EventType.LOGIN_DENIED, "Daily limit already reached", "login_denied"),
    (EventType.BONUS_TAKEN, "Web Admin took -15m", "bonus_taken") })
    Debug.Assert(EventFeed.Kind(type, details) == kind, $"{type} '{details}' -> {EventFeed.Kind(type, details)}");
Console.WriteLine("✅ Dashboard Read Model Passed.");

var hostSrc = File.ReadAllText(Path.Combine(RepoRoot(), "src/ParentalControl.Service/Web/WebServerHost.cs"));
var apiRoutes = Regex.Matches(hostSrc, @"Map(?:Get|Post|Put|Delete)\(""(/api/[^""]*)""").Select(m => m.Groups[1].Value).ToHashSet();
var apiRefs = Directory.EnumerateFiles(Path.Combine(RepoRoot(), "src/ParentalControl.Service/wwwroot"), "*.*", SearchOption.AllDirectories)
    .Where(p => p.EndsWith(".js") || p.EndsWith(".html"))
    .SelectMany(p => Regex.Matches(File.ReadAllText(p), @"/api/[A-Za-z0-9_/-]+").Select(m => (File: p, Route: m.Value))).ToList();
Debug.Assert(apiRefs.Count > 0 && apiRoutes.Count > 0, "Expected API references and routes");
foreach (var (apiFile, route) in apiRefs)
    Debug.Assert(route.EndsWith('/') ? apiRoutes.Any(r => r.StartsWith(route)) : apiRoutes.Contains(route), $"{route} in {apiFile} has no route");
Console.WriteLine("✅ Web API Routes Passed.");
```

- [ ] **Step 2: Run, expect a compile failure** (`ChildStatus` not found).
- [ ] **Step 3: Implement.** `Kind` matches the prefixes in the test (`StartsWith`, ordinal); anything else is `type.ToString().ToLowerInvariant()`. Add the dashboard fields. Give `UseStaticFiles` an `OnPrepareResponse` that sets `Cache-Control: no-cache`, so an updated service is never paired with stale modules.
- [ ] **Step 4: Run tests and build, expect PASS.** Manual (console mode, signed in): `/api/admin/dashboard` returns `children` for an offline restricted user; `curl -I http://localhost:5050/assets/css/tokens.css` shows `Cache-Control: no-cache`.
- [ ] **Step 5: Commit** `feat(api): per-child status and recent events on the admin dashboard`

### Task 3: App shell, router, store, shared UI and copy

**Skills:** `ui-ux-pro-max` (shell, nav, states), `mobile-native`.

**Files:**
- Rewrite: `src/ParentalControl.Service/wwwroot/admin/index.html`, `css/admin.css`
- Create: `js/admin/main.js`, `js/admin/api.js`, `js/admin/store.js`, `js/admin/ui.js`, `js/components/dom.js`, `js/components/sheet.js`
- Create stubs: `js/admin/tabs/{home,screen,schedule,schedule-editor,activity,settings}.js`, `js/components/{request-card,decline-sheet,message-sheet}.js`, empty `css/components.css` and `css/admin/{home,screen,schedule,activity,settings}.css` (all linked from `index.html`)
- Delete: `js/admin.js`
- Modify: `i18n/id.json`, `i18n/en.json`

(All paths under `src/ParentalControl.Service/wwwroot/`. This task touches no C#.)

**Interfaces (produced; every later task uses these):**

`js/components/dom.js` (imports nothing):
- `el(tag: string, attrs?: object, ...children: (Node|string|null)[]): HTMLElement`. `on*` attrs become listeners, boolean `false`/null attrs are omitted, strings become text nodes.
- `icon(name: 'home'|'calendar'|'chart'|'sliders'|'lock'|'message'|'screen'|'back'|'close'|'sun'|'moon', size = 20): SVGElement` (paths copied from the mockup).

`js/components/sheet.js`:
- `openSheet({title: string, subtitle?: string, content: Node, onClose?: () => void}): {close(): void, root: HTMLDialogElement}`. A `<dialog>` shown modally: bottom-anchored under 900 px, centred above. Closes on Esc, backdrop tap and `hashchange`; removes itself from the DOM on close.

`js/admin/api.js`:
- `api(path: string, {method?: string, body?: object, timeoutMs?: number = 8000} = {}): Promise<any>`. JSON-encodes `body`; 401 → `location.href = '/admin'` and never resolves; otherwise throws `{status: number, serverMessage?: string}` (`status: 0` for network error or timeout).

`js/admin/store.js` (`export const store`):
- `store.data` (last dashboard or null), `store.settings` (last settings or null), `store.online: boolean`, `store.updatedAt: Date|null`
- `store.subscribe(fn: () => void): () => void`
- `store.refresh(): Promise<void>`, `store.loadSettings(): Promise<void>`, `store.start(): void` (polls every 10 s)
- `store.child(username: string): object|null` (case-insensitive)
- Offline = network error, timeout or status ≥ 500 on the dashboard poll. A poll is skipped while one is in flight, so an old answer never overwrites a newer one. `data` is kept while offline.

`js/admin/ui.js`:
- `toast(message: string, {kind?: 'info'|'error', actionLabel?: string, onAction?: () => void} = {}): void`. One at a time, `role="status"` (`alert` for errors); info hides after 2.6 s, errors stay until dismissed or replaced.
- `runAction({key: string, run: () => Promise<any>, failMessage: string, doneMessage?: string}): Promise<boolean>`. While `key` is in flight a second call returns false without running. On failure: error toast with `common.retry_action` ("Ulangi") that calls `runAction` again with the same arguments. For status 409 show `component.request.already` and no retry. Always ends with `store.refresh()`.
- `isBusy(key: string): boolean`
- `confirmSheet({title, body, confirmLabel, danger?: boolean}): Promise<boolean>`
- `applyOnline(root: ParentNode = document): void`: disables `[data-needs-pc]` while offline, restoring controls that were not disabled for another reason.
- `formatDuration(minutes: number): string` (uses `admin.unit.min` / `admin.unit.hour_min`)
- `skeleton(cards = 2): HTMLElement` (static blocks, no animation)
- `noChildren(): HTMLElement` (title, body and the PC hint)

`js/admin/main.js` router and view contract:
- Routes: `#/beranda` (default and unknown), `#/jadwal`, `#/jadwal/<user>`, `#/layar/<user>`, `#/aktivitas`, `#/pengaturan`. `<user>` is `encodeURIComponent(username)`.
- Each tab module exports `mount(root: HTMLElement, params: {user?: string}): {unmount?(): void, canLeave?(): Promise<boolean>} | void`. Modules: `home`, `schedule` (`#/jadwal`), `schedule-editor` (`#/jadwal/<user>`), `screen`, `activity`, `settings`.
- Leaving a route or changing language first awaits `canLeave()`; on false the previous hash is restored. Changing language remounts the current view.
- `document.body.dataset.route` holds the module name. For `schedule-editor` the app header and nav are hidden (the editor draws its own).
- Nav entries are one array (Beranda, Jadwal, Aktivitas, Pengaturan) laid out with `grid-auto-flow: column`, so project 5 adds Chat as a fifth entry without CSS changes. `#/layar` highlights Beranda, `#/jadwal/<user>` highlights Jadwal.

**Layout** (boards `Main`, `AdminDesktop`, `States`):
- Under 900 px: header (app title, today's date and time, ID/EN button, theme button), `<main>`, bottom nav with `padding-bottom: env(safe-area-inset-bottom)`.
- From 900 px: 240 px side menu holding the title, nav and version; `<main>` max 1180 px.
- `index.html` has `<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">` and `<meta name="app-version" content="__APP_VERSION__">`; keeps the inline theme snippet.
- Offline banner above `<main>` with `admin.offline.*` and a "Coba sekarang" button calling `store.refresh()`; `<main>` content drops to `opacity: .6`.

**Copy.** Add these keys, replacing the value where the key exists. Keep the other old `admin.*` keys for the tab tasks to reuse (Task 11 deletes the unused ones). Wording follows the mockup.

| key | id | en |
|---|---|---|
| common.retry_action | Ulangi | Retry |
| common.back | Kembali | Back |
| admin.app.title | Kontrol Orang Tua | Parental Control |
| admin.nav.home | Beranda | Home |
| admin.nav.schedule | Jadwal | Schedule |
| admin.nav.activity | Aktivitas | Activity |
| admin.nav.settings | Pengaturan | Settings |
| admin.header.lang_aria | Ganti bahasa | Change language |
| admin.header.theme_aria | Ganti tema | Change theme |
| admin.offline.title | PC rumah tidak menjawab | The home PC is not answering |
| admin.offline.body | Data terakhir dari {time}. Mencoba lagi tiap 10 detik. | Last data from {time}. Retrying every 10 seconds. |
| admin.offline.never | Belum ada data. Mencoba lagi tiap 10 detik. | No data yet. Retrying every 10 seconds. |
| admin.offline.retry | Coba sekarang | Try now |
| admin.empty.title | Belum ada akun anak | No child accounts yet |
| admin.empty.body | Pilih akun Windows anak lewat aplikasi setup di PC rumah. Setelah itu kartunya muncul di sini. | Pick the child's Windows account in the setup app on the home PC. Their card then appears here. |
| admin.empty.hint | Di PC: Start › Parental Control | On the PC: Start › Parental Control |
| admin.fail.grant | Gagal mengubah waktu {user}: PC tidak merespons. | Could not change {user}'s time: the PC did not respond. |
| admin.fail.generic | Tindakan gagal: PC tidak merespons. | Action failed: the PC did not respond. |
| admin.home.min_left | menit lagi | minutes left |
| admin.home.used | Terpakai {used} dari {total} mnt | Used {used} of {total} min |
| admin.home.until | Main sampai {time} | Play until {time} |
| admin.home.no_limit | Belum ada batas | No limit set |
| admin.home.online | Online | Online |
| admin.home.online_app | Online · {app} | Online · {app} |
| admin.home.locked | Terkunci | Locked |
| admin.home.offline | Offline | Offline |
| admin.home.offline_since | Offline · terakhir {time} | Offline · last seen {time} |
| admin.home.lock | Kunci | Lock |
| admin.home.message | Pesan | Message |
| admin.home.screen | Layar | Screen |
| admin.home.granted | {user} +{minutes} mnt | {user} +{minutes} min |
| admin.home.granted_until | {user} +{minutes} mnt (boleh sampai {time}) | {user} +{minutes} min (until {time}) |
| admin.home.taken | {user} −{minutes} mnt | {user} −{minutes} min |
| admin.home.other_sessions | Sesi lain | Other sessions |
| admin.home.events | Kejadian terakhir | Recent events |
| admin.home.no_events | Belum ada kejadian. | Nothing yet. |
| admin.home.message_sent | Pesan terkirim ke {user} | Message sent to {user} |
| admin.home.approved | Disetujui: {user} +{minutes} mnt | Approved: {user} +{minutes} min |
| admin.home.approved_schedule | Jadwal {user} disetujui | {user}'s schedule change approved |
| admin.home.declined | Permintaan {user} ditolak | Declined {user}'s request |
| admin.event.login | {user} login | {user} signed in |
| admin.event.logout | {user} logout | {user} signed out |
| admin.event.sleep | PC {user} tidur | {user}'s PC went to sleep |
| admin.event.wake | PC {user} bangun | {user}'s PC woke up |
| admin.event.limit_reached | Waktu {user} habis | {user} ran out of time |
| admin.event.forced_logout | {user} di-logout paksa | {user} was force signed out |
| admin.event.login_denied | Login {user} ditolak | {user}'s sign-in was refused |
| admin.event.clock_tamper | Jam PC diubah | The PC clock was changed |
| admin.event.session_locked | Layar {user} terkunci | {user}'s screen locked |
| admin.event.session_unlocked | Layar {user} dibuka | {user}'s screen unlocked |
| admin.event.security_alert | Peringatan keamanan | Security alert |
| admin.event.prompt_sent | Pesan dikirim ke {user} | Message sent to {user} |
| admin.event.prompt_answered | {user} menjawab pesan | {user} answered a message |
| admin.event.prompt_timeout | {user} tidak menjawab pesan | {user} did not answer |
| admin.event.bonus_taken | Waktu {user} dikurangi | Time taken from {user} |
| admin.event.granted | {user} diberi tambahan waktu | {user} got extra time |
| admin.event.approved | Permintaan {user} disetujui | {user}'s request approved |
| admin.event.declined | Permintaan {user} ditolak | {user}'s request declined |
| admin.event.system_user | Sistem | System |
| admin.lock.title | Kunci layar {user}? | Lock {user}'s screen? |
| admin.lock.intro | Layar terkunci dan waktu berhenti dihitung. {user} bisa login lagi kalau masih ada sisa waktu. | The screen locks and time stops counting. {user} can sign in again if time is left. |
| admin.lock.delay_label | Peringatan sebelum terkunci | Warning before locking |
| admin.lock.delay_0 | Langsung | Now |
| admin.lock.delay_15 | 15 dtk | 15 s |
| admin.lock.delay_30 | 30 dtk | 30 s |
| admin.lock.delay_60 | 1 mnt | 1 min |
| admin.lock.confirm_now | Kunci sekarang | Lock now |
| admin.lock.confirm_in | Kunci dalam {seconds} detik | Lock in {seconds} seconds |
| admin.lock.logoff | Logout paksa · game yang belum disimpan hilang | Force sign-out · unsaved games are lost |
| admin.lock.logoff_confirm | Paksa logout {user}? Pekerjaan yang belum disimpan akan hilang. | Force {user} to sign out? Unsaved work will be lost. |
| admin.lock.logoff_action | Logout paksa | Force sign-out |
| admin.lock.locked_done | {user} akan dikunci | {user} will be locked |
| component.request.title | Permintaan waktu · {time} | Time request · {time} |
| component.request.body | {user} minta +{minutes} menit | {user} asks for +{minutes} minutes |
| component.request.schedule_body | {user} minta jadwal {date}: {minutes} mnt, {start}–{end} | {user} asks for {date}: {minutes} min, {start}–{end} |
| component.request.approve | Setujui | Approve |
| component.request.give15 | Beri 15 | Give 15 |
| component.request.decline | Tolak | Decline |
| component.request.already | Permintaan ini sudah diputuskan. | This request was already decided. |
| component.decline.title | Tolak permintaan {user} | Decline {user}'s request |
| component.decline.reason_label | Alasan (dikirim ke {user}) | Reason (sent to {user}) |
| component.decline.homework | Belum selesai tugas | Homework not done |
| component.decline.bedtime | Waktunya tidur | Bedtime |
| component.decline.meal | Waktunya makan | Meal time |
| component.decline.rules | Melanggar aturan | Broke a rule |
| component.decline.none | Tanpa alasan | No reason |
| component.decline.custom | Atau tulis alasan sendiri… | Or write your own reason… |
| component.decline.submit | Tolak permintaan | Decline request |
| component.message.title | Pesan ke {user} | Message to {user} |
| component.message.label | Isi pesan | Message |
| component.message.options | Pilihan jawaban | Answer options |
| component.message.option_new | Jawaban baru | New answer |
| component.message.option_add | + Tambah | + Add |
| component.message.option_remove | Hapus {option} | Remove {option} |
| component.message.options_hint | Kosongkan untuk memakai preset balasan dari Pengaturan. | Leave empty to use the reply presets from Settings. |
| component.message.monitor | Layar tujuan | Target screen |
| component.message.monitor_auto | Otomatis (layar aktif) | Automatic (active screen) |
| component.message.monitor_1 | Monitor 1 | Monitor 1 |
| component.message.monitor_2 | Monitor 2 | Monitor 2 |
| component.message.urgent | Mendesak (pakai bunyi) | Urgent (with sound) |
| component.message.send | Kirim | Send |
| component.message.note | {user} punya 120 detik untuk menjawab. Kalau PC mati, pesan dikirim saat PC menyala. | {user} has 120 seconds to answer. If the PC is off, it is sent when it turns on. |
| admin.screen.back | Beranda · Layar | Home · Screen |
| admin.screen.latest | Tangkapan terakhir · {time} | Latest capture · {time} |
| admin.screen.none | Belum ada tangkapan. | No captures yet. |
| admin.screen.offline | {user} sedang offline atau terkunci. Tangkapan layar bisa diambil saat layarnya aktif. | {user} is offline or locked. Screenshots work once their screen is active. |
| admin.screen.capture | Ambil sekarang | Capture now |
| admin.screen.watch | Pantau 10 dtk | Watch 10 s |
| admin.screen.watching | Memantau… | Watching… |
| admin.screen.telegram | Kirim ke Telegram | Send to Telegram |
| admin.screen.telegram_done | Terkirim ke Telegram | Sent to Telegram |
| admin.screen.earlier | Sebelumnya | Earlier |
| admin.sched.week | Jadwal mingguan | Weekly schedule |
| admin.sched.today | hari ini | today |
| admin.sched.custom | khusus | custom |
| admin.sched.exceptions | Pengecualian | Exceptions |
| admin.sched.no_exceptions | Belum ada pengecualian. | No exceptions yet. |
| admin.sched.edit | Ubah jadwal | Edit schedule |
| admin.sched.add_exception | Tambah pengecualian | Add exception |
| admin.sched.summary | {m} mnt · {start}–{end} | {m} min · {start}–{end} |
| admin.editor.title | Jadwal {user} | {user}'s schedule |
| admin.editor.standard | Jadwal standar | Standard schedule |
| admin.editor.standard_hint | Dipakai di hari yang tidak punya jadwal khusus. | Used on days without a custom schedule. |
| admin.editor.minutes | Menit | Minutes |
| admin.editor.from | Mulai | From |
| admin.editor.until | Sampai | Until |
| admin.editor.date | Tanggal | Date |
| admin.editor.quick_fill | Isi cepat | Quick fill |
| admin.editor.preset_school | Hari sekolah | School days |
| admin.editor.preset_weekend | Akhir pekan | Weekend |
| admin.editor.preset_reset | Semua standar | All standard |
| admin.editor.custom_day | Jadwal khusus | Custom schedule |
| admin.editor.tag_custom | KHUSUS | CUSTOM |
| admin.editor.tag_standard | STANDAR | STANDARD |
| admin.editor.less | Kurangi 15 menit | 15 minutes less |
| admin.editor.more | Tambah 15 menit | 15 minutes more |
| admin.editor.remove_exception | Hapus pengecualian | Remove exception |
| admin.editor.remove_confirm | Hapus pengecualian {date}? | Remove the exception for {date}? |
| admin.editor.remove | Hapus | Remove |
| admin.editor.dirty | Ada perubahan belum disimpan | You have unsaved changes |
| admin.editor.saved | Jadwal {user} tersimpan | {user}'s schedule saved |
| admin.editor.discard_title | Buang perubahan? | Discard changes? |
| admin.editor.discard_body | Perubahan jadwal belum disimpan. | The schedule changes are not saved. |
| admin.editor.discard | Buang | Discard |
| admin.editor.standard_name | Jadwal standar | Standard schedule |
| admin.editor.invalid_minutes | {day}: menit harus antara 1 dan 1440. | {day}: minutes must be 1 to 1440. |
| admin.editor.invalid_window | {day}: jam mulai harus sebelum jam selesai. | {day}: the start must be before the end. |
| admin.act.screen_time | Waktu layar | Screen time |
| admin.act.timeline | Linimasa per jam | Timeline by hour |
| admin.act.top_apps | Aplikasi teratas | Top apps |
| admin.act.other | Lainnya | Other |
| admin.act.none | Belum ada aktivitas pada periode ini. | No activity in this period. |
| admin.act.all | Semua | All |
| admin.act.today | Hari ini | Today |
| admin.act.yesterday | Kemarin | Yesterday |
| admin.act.week | 7 hari | 7 days |
| admin.act.date | Pilih tanggal | Pick a date |
| admin.act.hour | {from}:00–{to}:00 · {m} mnt | {from}:00–{to}:00 · {m} min |
| admin.set.language | Bahasa | Language |
| admin.set.theme | Tema | Theme |
| admin.set.notifications | Notifikasi Telegram | Telegram notifications |
| admin.set.notify_signin | Anak login | Child signs in |
| admin.set.notify_signout | Anak logout | Child signs out |
| admin.set.notify_admin | Peringatan: admin login | Alert: administrator signs in |
| admin.set.limits | Peringatan & permintaan | Warnings & requests |
| admin.set.intervals | Peringatan sisa waktu (menit, pisahkan dengan koma) | Time-left warnings (minutes, comma separated) |
| admin.set.intervals_hint | Contoh: 15,5,1. Kosongkan untuk mematikan. | Example: 15,5,1. Empty turns them off. |
| admin.set.intervals_invalid | Isi angka 1–1440, pisahkan dengan koma. | Use numbers 1–1440, separated by commas. |
| admin.set.max_requests | Batas permintaan per hari | Requests per day |
| admin.set.max_requests_hint | 0 mematikan permintaan. | 0 turns requests off. |
| admin.set.max_requests_invalid | Isi angka 0–100. | Use a number from 0 to 100. |
| admin.set.presets | Preset balasan (satu per baris) | Reply presets (one per line) |
| admin.set.saved | Pengaturan tersimpan | Settings saved |
| admin.set.updates | Pembaruan | Updates |
| admin.set.check | Cek | Check |
| admin.set.up_to_date | {version} · sudah terbaru | {version} · up to date |
| admin.set.sign_out | Keluar | Sign out |
| login.hint | Kode ditempel atau diisi otomatis langsung terkirim saat lengkap. | A pasted or autofilled code is sent as soon as it is complete. |

Day names reuse the existing `admin.day.*` keys.

- [ ] **Step 1: Add the keys**, then run the tests: the i18n parity check passes.
- [ ] **Step 2: Implement** `dom.js`, `sheet.js`, `api.js`, `store.js`, `ui.js`, `main.js`, the shell HTML/CSS and the stubs. Each tab stub renders its title and `skeleton()`/`noChildren()` from the store. Component stubs export the signatures in Task 4 and do nothing. Delete `admin.js`.
- [ ] **Step 3: Run tests, build and the JS syntax gate → PASS.**
- [ ] **Step 4: Manual**, 390 px and 1280 px:
  - each route renders; the nav highlight follows; back/forward work; `#/jadwal/Nama%20Anak%20%231` reaches the editor with `params.user === 'Nama Anak #1'`;
  - stop the service → offline banner within 10 s, controls disabled, "Coba sekarang" works; restart → login page;
  - in DevTools, block the dashboard request so it never answers → offline within about 8 s;
  - storage blocked → page still renders; ID/EN and theme buttons work.
- [ ] **Step 5: Commit** `feat(web): admin shell with tabs, router, store and offline states`

### Task 4: Reusable request card, decline sheet and message sheet

**Skills:** `emil-design-eng` (sheet enter/exit), `mobile-native`.

**Files:**
- Implement: `js/components/request-card.js`, `js/components/decline-sheet.js`, `js/components/message-sheet.js`, `css/components.css`
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Consumes: `el`, `icon`, `openSheet` (Task 3), `t` from `/assets/js/i18n.js`. **Nothing from `js/admin/`**: project 5 mounts these inside a chat.
- Produces (document each in a header comment):
  - `createRequestCard({request, busy?: boolean, onApprove(minutes: number): void, onDecline(): void}): HTMLElement`
    where `request` is a dashboard `requests[]` item (`{id, username, requestType, requestedMinutes, targetDate, requestedStart, requestedEnd, reason, createdAt}`). Buttons: Setujui → `onApprove(requestedMinutes)`, Beri 15 → `onApprove(15)`, Tolak → `onDecline()`. Beri 15 is omitted for `schedule_change` and when `requestedMinutes <= 15`. All carry `data-needs-pc`.
  - `openDeclineSheet({username, requestedMinutes, quote, childLang: 'id'|'en', onSubmit(reason: string): void}): {close()}`
  - `openMessageSheet({username, onSubmit({message, urgency: 'NORMAL'|'URGENT', targetDisplay: -1|0|1, customOptions: string|null}): void}): {close()}`
  - Sheets close first, then call `onSubmit` (the caller's retry toast keeps the payload).
- CSS for `<dialog>` sheets also lives in `components.css`.

**Decisions (board `Sheets`):**
- Decline: five single-choice rows, "Tanpa alasan" preselected, then a text input (max 200). Non-blank custom text wins over the selected row. The reason sent is the sentence below in `childLang` (the server's `language_preset`, which is what the child reads), not the button label. The ID sentences are Telegram's, verbatim. Submit button uses `--danger-solid` / `--on-danger`.

```js
const REASONS = {
  id: { homework: 'Selesaikan tugas sekolah terlebih dahulu.', bedtime: 'Sudah waktunya tidur/istirahat.', meal: 'Waktunya makan bersama keluarga.', rules: 'Waktu bermain dibatasi karena melanggar aturan.', none: 'Permintaan ditolak oleh orang tua.' },
  en: { homework: 'Finish your schoolwork first.', bedtime: 'It is time to sleep and rest.', meal: 'It is time for a family meal.', rules: 'Play time is limited because a rule was broken.', none: 'Your parent declined the request.' }
};
```

- Message: textarea (required, Send disabled while blank); answer chips with add and remove (`|` is stripped from each, blanks ignored, joined with `|`, none → `null`); target screen select; urgent switch (`role="switch"`, `aria-checked`); Send; the 120 s note.
- Motion: sheet slides up 250 ms `var(--ease-out)`, exit faster than enter; reduced motion fades only.

- [ ] **Step 1: Write the failing test**

```csharp
var declineJs = File.ReadAllText(Path.Combine(RepoRoot(), "src/ParentalControl.Service/wwwroot/js/components/decline-sheet.js"));
var botSrc = File.ReadAllText(Path.Combine(RepoRoot(), "src/ParentalControl.Core/Services/TelegramBotService.cs"));
foreach (var sentence in new[] { "Selesaikan tugas sekolah terlebih dahulu.", "Sudah waktunya tidur/istirahat.", "Waktunya makan bersama keluarga.", "Waktu bermain dibatasi karena melanggar aturan.", "Permintaan ditolak oleh orang tua." })
    Debug.Assert(declineJs.Contains(sentence) && botSrc.Contains(sentence), $"Web and Telegram decline reason differ: {sentence}");
foreach (var f in Directory.EnumerateFiles(Path.Combine(RepoRoot(), "src/ParentalControl.Service/wwwroot/js/components"), "*.js"))
    Debug.Assert(!File.ReadAllText(f).Contains("/assets/js/admin/"), $"Component depends on the admin app: {f}");
Console.WriteLine("✅ Reusable Web Components Passed.");
```

- [ ] **Step 2: Run, expect failure** (stub has no sentences).
- [ ] **Step 3: Implement** the three modules and their CSS.
- [ ] **Step 4: Run tests and syntax gate → PASS.** Manual, from the console on `/admin`: `const m = await import('/assets/js/components/message-sheet.js'); m.openMessageSheet({username:'Raka', onSubmit: console.log})`, and the same for the other two; check Esc, backdrop tap, keyboard order, both themes.
- [ ] **Step 5: Commit** `feat(web): reusable request card, decline sheet and message sheet`

### Task 5: Beranda and lock sheet

**Skills:** `ui-ux-pro-max`, `emil-design-eng`, `mobile-native`.

**Files:**
- Implement: `js/admin/tabs/home.js`, `css/admin/home.css`; create `js/admin/tabs/lock-sheet.js`

**Interfaces:**
- Consumes: Task 3 `store`, `api`, `runAction`, `isBusy`, `confirmSheet`, `applyOnline`; Task 4's three functions; Task 1 and 2 HTTP shapes.
- Produces: `openLockSheet({username, sessionId}): void`.

**Decisions (boards `Main`, `AdminDesktop`):**
- Order: one request card per `PENDING` request; child cards (grid `repeat(auto-fit, minmax(min(100%, 320px), 1fr))`); "Sesi lain" (only when an unrestricted session is active); recent events.
- Child card: initial avatar, name, status dot and line (`currentApp` only when `isAppLive`, one line with ellipsis); remaining minutes large; bar width = `remaining / max(totalAllowed, 1)`; "Terpakai X dari Y mnt" and "Main sampai HH:mm". `hasLimit === false` → "Belum ada batas" replaces number, bar and the two lines. Colour `--warning` when `remaining <= 10`.
- `−15 / +15 / +30 / +60` → `POST /api/admin/grant {userId, minutes}` at once, no confirm. Busy key `grant:<userId>` disables all four; the tapped one shows `…`. Toast uses `scheduleEndExtendedTo` when present.
- Kunci → lock sheet (disabled without a session). Pesan → message sheet → `POST /api/admin/prompt/send {username, ...payload}`. Layar → `#/layar/<user>`. From 900 px a fourth button, Jadwal → `#/jadwal/<user>`.
- Request card: approve → `POST /api/admin/resolve-request {requestId, action:'approve', minutes}`; decline → decline sheet with `childLang = store.settings?.languagePreset ?? 'id'` → `{requestId, action:'decline', reason}`.
- Lock sheet: delays Langsung / 15 / 30 / 60 s, 15 preselected, CTA label follows the choice → `POST /api/admin/lock-session {sessionId, seconds}`. Below it, force logoff in `--danger` → `confirmSheet` → `POST /api/admin/force-logoff {sessionId}`.
- Sesi lain: name, current app, Pesan and Kunci (the sheet includes force logoff).
- Events: time, then `admin.event.<kind>` with the user name (`admin.event.system_user` when null). Map kinds to keys with a literal object.
- Re-render only when `children`, `requests`, `events`, `sessions` or a busy key changed (compare a JSON signature), keeping focus on the same control.

- [ ] **Step 1: Implement** `home.js`, `lock-sheet.js`, `home.css`. Call `applyOnline(root)` after each render.
- [ ] **Step 2: Tests, build, syntax gate → PASS.**
- [ ] **Step 3: Manual** at 390 px and 1280 px with one child signed in and one offline: each time button once (double-tap +30 sends one request, check the Network tab); approve, give 15, decline with a preset and with custom text (the child's popup shows the reason); lock with each delay (Langsung locks with no popup, 30 s really waits 30 s); force logoff; message with two options and urgent; stop the service then tap +15 → toast with "Ulangi"; keep a sheet open through two polls → typed text stays.
- [ ] **Step 4: Commit** `feat(web): Beranda with child cards, requests and lock sheet`

### Task 6: Screen view

**Skills:** `mobile-native`.

**Files:**
- Implement: `js/admin/tabs/screen.js`, `css/admin/screen.css`

**Interfaces:**
- Consumes: Task 3 shell. Endpoints: `captures/latest?user=`, `captures/recent?user=&limit=10`, `capture/request`, `capture/heartbeat?user=`, `capture/telegram?id=` (all under `/api/admin/`; image `url` comes from the response).

**Decisions (`Main`, screen branch):** back link "Beranda · Layar" to `#/beranda`; child name; 16:10 viewport (tap opens a full-screen `<dialog>`); "Ambil sekarang" and "Pantau 10 dtk" side by side; "Kirim ke Telegram"; 3-column "Sebelumnya" thumbnails that swap the main image. No active unlocked session → `admin.screen.offline`, capture and watch disabled, history still shown. Unknown user → `#/beranda`.
Port timing from the old `admin.js`: after a capture request reload at 2, 4.5 and 7 s; while watching reload every 10 s and send the heartbeat every 60 s. `unmount()` clears every timer and, if watching, sends `{username, mode:'watch', enableWatch:false}` (ignore errors). The session going locked or offline also ends watch mode.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Tests and syntax gate → PASS.**
- [ ] **Step 3: Manual:** capture; watch for over a minute (heartbeat visible); leave the view → one `enableWatch:false` request and no further capture calls; send to Telegram (with and without a configured chat); offline child.
- [ ] **Step 4: Commit** `feat(web): screen view opened from a child card`

### Task 7: Schedule tab and editor page

**Skills:** `ui-ux-pro-max`, `emil-design-eng` (day expand), `mobile-native`.

**Files:**
- Create: `js/admin/schedule-model.js`
- Implement: `js/admin/tabs/schedule.js`, `js/admin/tabs/schedule-editor.js`, `css/admin/schedule.css`

**Interfaces:**
- Consumes: Task 3 shell. `GET/POST /api/admin/schedule`, `POST/DELETE /api/admin/schedule-exception` (unchanged).
- `schedule-model.js` (pure, **no imports**, never mutates its input). `draft = {base: {dailyMinutes, scheduleStart, scheduleEnd}, days: [{dayOfWeek, isCustom, dailyMinutes, scheduleStart, scheduleEnd}]}`, `days` in Monday-first order as the server sends them:
  - `fromResponse(data): draft`
  - `setBase(draft, patch): draft` (non-custom days follow the base)
  - `setDay(draft, dayOfWeek, patch): draft`
  - `setCustom(draft, dayOfWeek, on): draft` (off copies the base back)
  - `stepMinutes(draft, dayOfWeek, delta): draft` (clamped 1–1440)
  - `applyPreset(draft, 'school'|'weekend'|'reset'): draft`
  - `validate(draft): {kind: 'minutes'|'window', dayOfWeek: number|null} | null` (`null` day = base)
  - `isDirty(a, b): boolean`
  - `toPayload(userId, draft): object` (`{userId, baseDailyMinutes, baseScheduleStart, baseScheduleEnd, days}`)

**Decisions:**
- `#/jadwal`: child pills; weekly list (today highlighted, custom tagged); upcoming exceptions; "Ubah jadwal" (primary) and "Tambah pengecualian" (opens the editor and focuses the exception form).
- Editor (board `ScheduleEditor`): own header with back; standard section; quick fill: Hari sekolah = Mon–Fri 90 min 15:00–20:00, Akhir pekan = Sat–Sun 240 min 08:00–22:00, Semua standar; seven expanding rows (one open at a time, `aria-expanded`) each with the custom switch, −/+ 15, minutes, from/until (`<input type="time">`); exceptions with remove (confirm sheet) and an add form (date defaults to tomorrow in **local** time, 120, 08:00–22:00).
- Sticky save bar only while `isDirty`: text, Batal (revert), Simpan (primary). Validation runs on Simpan; failure opens that day and shows `admin.editor.invalid_*` with the day name.
- Exceptions save immediately through their own endpoint and must not discard the unsaved draft (reload only the exception list).
- `canLeave()` → true when clean, else `confirmSheet` (discard). Also set `beforeunload` while dirty. The editor does not re-render from store polls. Unknown user → `#/jadwal`.

- [ ] **Step 1: Write the model check and run it** (fails: module missing). Save nothing to the repo.

```bash
node -e "
import('./src/ParentalControl.Service/wwwroot/js/admin/schedule-model.js').then(m => {
  const assert = require('node:assert');
  const days = [1,2,3,4,5,6,0].map(d => ({dayOfWeek:d, isCustom:false, dailyMinutes:120, scheduleStart:'08:00', scheduleEnd:'22:00'}));
  const a = m.fromResponse({baseDailyMinutes:120, baseScheduleStart:'08:00', baseScheduleEnd:'22:00', days});
  const day = (d, n) => d.days.find(x => x.dayOfWeek === n);
  const s = m.applyPreset(a, 'school');
  assert.deepStrictEqual([day(s,1).dailyMinutes, day(s,5).scheduleStart, day(s,5).scheduleEnd, day(s,6).isCustom], [90,'15:00','20:00',false]);
  const w = m.applyPreset(a, 'weekend');
  assert.deepStrictEqual([day(w,6).dailyMinutes, day(w,0).scheduleEnd, day(w,1).isCustom], [240,'22:00',false]);
  assert.strictEqual(m.isDirty(a, m.applyPreset(s, 'reset')), false);
  assert.strictEqual(day(a,1).isCustom, false);
  assert.strictEqual(day(m.stepMinutes(m.setDay(a,1,{isCustom:true,dailyMinutes:10}),1,-15),1).dailyMinutes, 1);
  assert.strictEqual(day(m.setBase(s,{dailyMinutes:60}),6).dailyMinutes, 60);
  assert.deepStrictEqual(m.validate(m.setDay(a,3,{isCustom:true,scheduleStart:'20:00',scheduleEnd:'20:00'})), {kind:'window', dayOfWeek:3});
  assert.deepStrictEqual(m.validate(m.setDay(a,3,{isCustom:true,dailyMinutes:NaN})), {kind:'minutes', dayOfWeek:3});
  assert.deepStrictEqual(m.validate(m.setBase(a,{scheduleEnd:''})), {kind:'window', dayOfWeek:null});
  assert.strictEqual(m.validate(s), null);
  console.log('schedule-model OK');
}).catch(e => { console.error(e.message); process.exit(1); })"
```

- [ ] **Step 2: Implement the model; rerun → `schedule-model OK`.**
- [ ] **Step 3: Implement** the tab, editor and CSS.
- [ ] **Step 4: Tests, build, syntax gate → PASS.** Manual: edit, save, reload and compare; each preset; invalid day blocked; leave with changes (tab, back button, language) → discard sheet; add and remove an exception with unsaved edits present; save bar does not cover the last row at 390 px with the keyboard open.
- [ ] **Step 5: Commit** `feat(web): schedule tab and editor page`

### Task 8: Activity tab

**Skills:** `dataviz` (load before writing chart code), `ui-ux-pro-max`.

**Files:**
- Implement: `js/admin/tabs/activity.js`, `css/admin/activity.css`

**Interfaces:**
- Consumes: Task 3 shell. `GET /api/admin/dashboard?user=&date=&range=day|week` (its own request; it does not use `store.data` for the chart).

**Decisions:** pills "Semua" plus each child; presets Hari ini / Kemarin / 7 hari plus a date input (local dates); total screen time from `totalMinutes`. Timeline: 24 columns from `hourlyTimeline`, one series in `--info`, height relative to the largest hour (week and "Semua" values can exceed 60), hour labels every 3 h; tapping or focusing a column shows `admin.act.hour` as text, and each column has that as `aria-label` (no hover-only tooltip). Top apps: group `appUsage` by `processName` (sum minutes, keep the title with the most minutes as a second line, plus the user name under "Semua"), top 8 then "Lainnya", bar relative to the first. No stacked bar, no 10-colour series. Empty → `admin.act.none`. Refresh every 10 s only while the selected range includes today; ignore a response that arrives after the filter changed.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Tests and syntax gate → PASS.** Manual at 390 px: no horizontal scroll, long window title truncates, switching pills quickly never shows the previous child's data, empty day, both themes.
- [ ] **Step 3: Commit** `feat(web): activity tab with hourly timeline and top apps`

### Task 9: Settings tab

**Skills:** `ui-ux-pro-max`, `mobile-native`.

**Files:**
- Implement: `js/admin/tabs/settings.js`, `css/admin/settings.css`

**Interfaces:**
- Consumes: Task 3 shell, `setTheme`/`getTheme`, `setLang`; Task 1 settings fields; `/api/admin/update/check`, `/api/admin/update/apply`, `/api/admin/logout`.

**Decisions:**
- Sections: language (2 choices) and theme (Sistem/Terang/Gelap), both per device and usable offline; notifications (the three existing toggles, each POSTs only its own field, revert on failure); warnings & requests (`alertIntervals`, `maxDailyRequests`, `promptResponsePresets`) with one Simpan; updates; sign out (`--danger`, a link to `/api/admin/logout`).
- Server settings render only after a successful `GET`. Until then show a skeleton and no form, so a save can never overwrite stored values with blanks. Telegram not configured → the existing `admin.settings.telegram_warning` banner.
- Client validation matches `SettingsInput`; a 400 shows its message.
- Updates: current version from `meta[name="app-version"]`; Cek (`timeoutMs: 20000`); when an update exists, a sheet with title, versions, release notes (lines as text nodes, dropping `##` and `**Full Changelog**`) and the existing apply button (`timeoutMs: 600000`).
- Polls do not re-render the form.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Tests and syntax gate → PASS.** Manual: each toggle persists after reload; `1, 15,5` reloads as `15,5,1`; limit 0 → the child portal shows requests disabled; `abc` rejected and nothing saved; type into presets and wait 30 s → text stays; update check; sign out.
- [ ] **Step 3: Commit** `feat(web): settings tab with the options moved from the desktop app`

### Task 10: Login page per mockup

**Skills:** `mobile-native`.

**Files:**
- Modify: `admin/login.html`, `js/login.js`

**Decisions (board `Login`):** shield icon (inline SVG, no emoji), title, intro, one real `<input name="code" inputmode="numeric" autocomplete="one-time-code" maxlength="6">` laid over six visual boxes (the next empty box gets the focus border), `login.hint`, primary button, error banner for `?error=1`. Submit automatically when six digits are present, once. Non-digits are stripped (so a pasted `481 920` works). Keep the theme and language buttons. The passkey footnote from the mockup is omitted (project 4).

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Tests and syntax gate → PASS.** Manual at 390 px: type, paste with a space, wrong code shows the error and an empty input, JS disabled still allows submit with the button.
- [ ] **Step 3: Commit** `feat(web): redesign the login page`

### Task 11: Guards and cleanup

**Files:**
- Test: `tests/ParentalControl.Tests/Program.cs`
- Modify: `i18n/id.json`, `i18n/en.json`, any `wwwroot` file a guard flags

- [ ] **Step 1: Write the tests**

```csharp
var webRoot = Path.Combine(RepoRoot(), "src/ParentalControl.Service/wwwroot");
Debug.Assert(!File.Exists(Path.Combine(webRoot, "js/admin.js")), "Old admin.js must be gone");
foreach (var dir in new[] { "js/admin", "js/components" })
    foreach (var f in Directory.EnumerateFiles(Path.Combine(webRoot, dir), "*.js", SearchOption.AllDirectories))
    {
        var src = File.ReadAllText(f);
        Debug.Assert(!src.Contains("innerHTML"), $"innerHTML in {f}");
        Debug.Assert(!Regex.IsMatch(src, @"(?<![\w.])(alert|confirm|prompt)\("), $"Browser dialog in {f}");
    }
foreach (var f in Directory.EnumerateFiles(webRoot, "*.css", SearchOption.AllDirectories))
{
    var css = File.ReadAllText(f);
    Debug.Assert(!css.Contains("infinite"), $"Looping animation in {f}");
    if (!f.EndsWith("tokens.css")) Debug.Assert(!Regex.IsMatch(css, @"#[0-9a-fA-F]{3,8}\b(?![^{}]*\{)"), $"Hex colour in {f}");
}
var webSources = string.Join("\n", Directory.EnumerateFiles(webRoot, "*.*", SearchOption.AllDirectories).Where(p => p.EndsWith(".js") || p.EndsWith(".html")).Select(File.ReadAllText));
var unused = idKeys.Keys.Where(k => (k.StartsWith("admin.") || k.StartsWith("component.")) && !webSources.Contains($"'{k}'") && !webSources.Contains($"\"{k}\"")).ToList();
Debug.Assert(unused.Count == 0, "Unused i18n keys: " + string.Join(", ", unused));
Console.WriteLine("✅ Web Admin Guards Passed.");
```

- [ ] **Step 2: Run, expect failure** (old keys unused).
- [ ] **Step 3: Delete** unused keys from both JSON files and any leftover stub text or dead CSS. If a guard flags a key that is built dynamically, replace the dynamic build with a literal map.
- [ ] **Step 4: Tests, build, syntax gate → PASS.**
- [ ] **Step 5: Commit** `test(web): guard the new admin structure and drop dead copy`

### Task 12: Worst-case data, phone polish and sign-off

**Skills:** `break-ui`, then `mobile-native`, then `emil-design-eng`.

**Files:** any `wwwroot` CSS/JS that needs a fix.

- [ ] **Step 1: Run `break-ui`** by overriding the dashboard, schedule and settings responses in the browser (no code left behind): a 40-character name without spaces, 0 children, 10 children, 0 and 1440 minutes, used > total, `hasLimit: false`, 5 pending requests, a 500-character request reason and window title, 30 exceptions, 12 reply options, both languages. Expected: no horizontal page scroll at 320 px and 390 px, nothing clipped without an ellipsis or wrap, no overlap with the nav, toast or save bar.
- [ ] **Step 2: `mobile-native` pass** on a real phone: safe areas, no input zoom, no tap highlight flashes, sheet scroll does not scroll the page, `theme-color` follows the theme (set from the computed `--surface` in JS, no hex in HTML).
- [ ] **Step 3: Motion review** with `emil-design-eng`, then reduced motion on: no transforms anywhere.
- [ ] **Step 4: Spec verification** with the service in console mode (port 5050 is held by the installed service; stop it first): every tab at 390 px and desktop in both themes and both languages; every action of the old dashboard still works (grant/take, approve/decline, lock, force logoff, message, capture/watch/Telegram, schedule/exception/presets, activity dates, notifications, update check, sign out).
- [ ] **Step 5: Fix what was found, run all gates, commit** `fix(web): worst-case data and phone polish for the admin`

---

## Deliberate departures from the mockup and spec

- Spec section 4 lists only existing endpoints, but the dashboard had no data for offline children or recent events. Task 2 adds fields; no new endpoints.
- "Sesi lain" keeps message, lock and force logoff for unrestricted sessions, which the old page offered and the mockup omits.
- The old −30 and −60 buttons are gone, as the mockup has −15 / +15 / +30 / +60.
- Exceptions have no label ("Libur sekolah" in the mockup): the table has no such column.
- A schedule-change request can be approved for that one day only; "make it permanent" stays in Telegram.
- The activity timeline is 24 hourly columns, not the mockup's 07–21 session strip, because the API returns minutes per hour.

## Open for phase 2c (not in this plan)

- `language_preset` (child-facing messages and agent language) has no web control, yet spec section 5 lists language among the things leaving WPF. Keep it in WPF or add it to the web before the WPF view is deleted.
- The editable child message templates in WPF `SettingsViewModel` have no stated new home.
