# Project 3: Schedule Exceptions, Turns and Frequent Apps Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Today-first schedule exceptions with presets on a dated calendar, turn-taking between siblings on one PC, a frequently-used-apps list, and two leftovers.

**Architecture:** Turn rules and state live in `Core` and take "which child is using the PC" as an argument, so the self-check runner tests them without Windows sessions; a 5 s service worker applies the effects. New HTTP routes go in their own `Web/*Endpoints.cs` files so parallel tasks do not share `WebServerHost.cs`. Web stays plain ES modules with the pure rules in `schedule-model.js`.

**Tech Stack:** .NET 8 (net8.0-windows), SQLite, ASP.NET Core minimal API, WPF, plain HTML/CSS/ES modules, `node` for the one pure JS test.

**Spec:** `docs/superpowers/specs/2026-12-11-project3-flows-turns-design.md`. Its "Decisions" are what this plan builds.

## Global Constraints

- Branch: `feat/project3-flows-turns`, based on `main`. Bring this spec and plan onto it first (commit `docs: add project 3 spec and plan`).
- Commit messages carry **no** `Co-Authored-By` or other attribution lines. Do not push.
- Never touch the installed service or `C:\ProgramData\ParentalControl`. Tests and manual runs set `PARENTAL_CONTROL_DATA_DIR` to a scratch folder.
- Build: `dotnet build ParentalControl.slnx -c Debug` → 0 errors.
- Tests: `dotnet run --project tests/ParentalControl.Tests -c Debug` → all `✅` lines, exit 0. `UpdateService CheckForUpdatesAsync` can fail with GitHub "Forbidden"; rerun once.
- JS gates (tasks touching `wwwroot`): `for f in $(git ls-files -co --exclude-standard 'src/ParentalControl.Service/wwwroot/js/*.js'); do node --check "$f" || echo "FAIL $f"; done` → no `FAIL`; `node tests/web/schedule-model.test.mjs` → exit 0.
- UI gate (tasks touching XAML): `dotnet run --project tests/ParentalControl.UiSmoke -c Debug -- <empty scratch folder>` → exit 0; open the PNGs of changed screens.
- Code identifiers, existing DB columns and existing API fields keep their names. API and schema changes are additive.
- Every web string is a key in both `i18n/id.json` and `i18n/en.json`; every agent string is a key in both `src/Shared/Strings.*.xaml`. Admin and component keys are written literally at the call site (a test flags unused ones). Never "grace", "bonus" or "extension". No emoji in new copy.
- Colours only from tokens. Muted text never on a raised surface. No `innerHTML`, no browser `alert`/`confirm`, no gradients, no `infinite` animations. Controls at least 40 px high (primary 44 px).
- `js/components/` never imports from `js/admin/`.
- Turn values: answer window **5 minutes**; choices **5** and **15** minutes; wrap-up default **10** (1–60), setting key `turn_wrapup_minutes`; hold ends after **10 minutes** of the requester not using the PC; cooldown after a parent's decline **15 minutes**; worker tick **5 s**; warning **60 s** before the lock.
- Exception values: range at most **92** days; start date not before today.
- Dates in APIs are `yyyy-MM-dd`, times `HH:mm`, both invariant.

## Review Focus

- The held child switches back, presses `Win+L` then unlocks, or signs out and in → they stay out. Tests in Tasks 3 and 6; checklist T4.
- The service restarts or the PC sleeps during a countdown or hold → it resumes from the row; a passed deadline locks at once; yesterday's rows close. Test in Task 3.
- Holder answers while the timer escalates, or web and Telegram decide together → the first wins, the second gets "already decided" and changes nothing. Test in Task 3.
- Both children still have the default identical window, or one has no limit → the holder gets the three choices, never a surprise forced lock. Test in Task 3.
- A holiday range covers today, existing exceptions and a year boundary → rows replaced, today's old window extension cleared, no duplicate days. Test in Task 5.

## File Map

```
src/ParentalControl.Core/Platform/{SessionManager,NativeMethods}.cs                     T1
src/ParentalControl.Core/Models/ErrorCodes.cs                                           T1
src/ParentalControl.Service/Web/{ApiError,ScheduleEndpoints,AppUsageEndpoints,TurnEndpoints}.cs  T1 stubs
tests/ParentalControl.Tests/Phase3/*.cs (stubs), tests/web/schedule-model.test.mjs      T1 stubs
tests/ParentalControl.Tests/Program.cs                                                  T1
Models/BonusGrant.cs, Web/WebServerHost.cs (grant, /api/request), admin/tabs/home.js, js/request.js   T2
src/ParentalControl.Core/{Turns/*,Data/TurnRequestRepository.cs,Data/DatabaseManager.cs,
  Data/SettingsRepository.cs,Models/SettingsInput.cs,Models/EventType.cs}               T3
Data/AppUsageRepository.cs, Web/AppUsageEndpoints.cs, admin/tabs/activity.js, css/admin/activity.css  T4
Data/ScheduleExceptionRepository.cs, Web/ScheduleEndpoints.cs, admin/schedule-model.js,
  admin/tabs/{schedule,schedule-editor,exception-sheet}.js, css/admin/schedule.css, js/request.js     T5
Service/{TurnWorker,SessionTracker,Program}.cs, Web/{TurnEndpoints,WebServerHost}.cs,
  Core/Services/TelegramBotService.cs, Core/Platform/PopupText.cs                       T6
src/ParentalControl.Agent/*, src/Shared/Strings.*.xaml, tests/ParentalControl.UiSmoke/* T7
request/index.html, js/{request,request-turn}.js, css/request.css, components/request-card.js,
  admin/tabs/{home,settings}.js, css/admin/home.css, Phase3/TurnApiChecks.cs            T8
Phase3/GuardChecks3.cs, README.md, CONTEXT.md                                           T9
```

(Web paths are under `src/ParentalControl.Service/wwwroot/`.)

## Waves

| Wave | Runs in parallel | Why it is safe | Suggested model |
|---|---|---|---|
| 1 | T1 | Creates every stub the others fill | Sonnet |
| 2 | T2, T3, T4 | Disjoint files. Only `i18n/*.json` is shared by T2 and T4: each adds its keys next to its own prefix; keep both sides on merge | Haiku for T2, T4; Sonnet for T3 |
| 3 | T5, T6 | T5 is web plus its own endpoint file; T6 is service and Core and adds no web strings | Sonnet for both |
| 4 | T7, T8 | T7 is the agent only; T8 is web only. Both need T6's API | Sonnet for T7, T8 |
| 5 | T9 | Touches the whole tree | Haiku |

Merge each wave into `feat/project3-flows-turns` and rerun the gates before the next.

---

### Task 1: Real lock state and scaffolding

**Files:** per the File Map.

**Interfaces (produced):**
- `SessionManager.IsSessionLocked(bool disconnected, int? sessionFlags)` → `disconnected || sessionFlags == 0`.
- `SessionManager.GetSessionFlags(int sessionId)` → `int?`: `WTSQuerySessionInformationW` with `WTSSessionInfoEx` (25); `null` unless the returned bytes are ≥ 20 and `Level` (offset 0) is 1; value is the Int32 at offset 16 (Windows 10/11: 0 locked, 1 unlocked). `GetSignedInSessions` uses both, so its `IsLocked` is true for a `Win+L` lock.
- Session lists on `SessionManager`: `GetSignedInSessions()` → every signed-in session with `IsLocked` and `Disconnected`; `GetConnectedSessions()` → not disconnected, `Win+L` locked or not (result popups and messages); `GetUnlockedSessions()` → in use now (not disconnected, not locked). The service's own lock disconnects, so a time-out, curfew or turn lock is in neither of the last two.
- `ParentalControl.Core.Models.ErrorCodes` string constants, with these values: `request.invalid`, `request.minutes_extension`, `request.minutes_schedule`, `request.no_child`, `request.disabled`, `request.pending`, `request.limit_reached`, `request.bad_date`, `turn.unknown_child`, `turn.no_holder`, `turn.holder_not_child`, `turn.same_child`, `turn.not_your_time`, `turn.already_open`, `turn.cooldown`, `turn.gone`, `exception.bad_date`, `exception.bad_window`, `exception.bad_minutes`, `exception.range`.
- `ParentalControl.Service.Web.ApiError.Result(string code, string message, int status = 400, object? args = null)` → JSON `{ error, code, args }`.
- Extension methods, empty bodies, called from `WebServerHost` before `app.RunAsync`: `app.MapScheduleEndpoints(Func<HttpContext,bool> checkAuth)`, `app.MapAppUsageEndpoints(checkAuth)`, `app.MapTurnEndpoints(checkAuth, SessionTracker tracker, TelegramBotService telegram, Serilog.ILogger logger)`.
- Test classes in `ParentalControl.Tests.Phase3`, each `static void Run()`, empty, called from `Program.cs` after `GuardChecks.Run()`: `LockStateChecks`, `LeftoverChecks`, `TurnChecks`, `AppRankChecks`, `ExceptionChecks`, `TurnApiChecks`, `GuardChecks3`.
- `tests/web/schedule-model.test.mjs`: loads the model through a data URL (it imports nothing), no tests yet:

```js
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';
const source = await readFile(new URL('../../src/ParentalControl.Service/wwwroot/js/admin/schedule-model.js', import.meta.url), 'utf8');
const model = await import('data:text/javascript,' + encodeURIComponent(source));
```

- [ ] **Step 1: Write the failing test** in `Phase3/LockStateChecks.cs`:

```csharp
Debug.Assert(SessionManager.IsSessionLocked(true, 1), "Disconnected counts as locked");
Debug.Assert(SessionManager.IsSessionLocked(false, 0), "Win+L: connected but locked");
Debug.Assert(!SessionManager.IsSessionLocked(false, 1), "In use");
Debug.Assert(!SessionManager.IsSessionLocked(false, null) && !SessionManager.IsSessionLocked(false, -1), "Unknown flags fall back to the connect state");
var mine = System.Diagnostics.Process.GetCurrentProcess().SessionId;
Debug.Assert(SessionManager.GetSessionFlags(mine) is null or 0 or 1, "Flags read at the right offset");
Console.WriteLine("✅ Session Lock State Passed.");
```

- [ ] **Step 2: Run → compile failure** (`IsSessionLocked` not found).
- [ ] **Step 3: Implement** the lock state and the stubs.
- [ ] **Step 4:** In `Program.cs`, make the "Web API Routes" check read every `src/ParentalControl.Service/Web/*.cs`, not only `WebServerHost.cs` (the `hasLimit` assertion keeps reading `WebServerHost.cs`).
- [ ] **Step 5: Build, tests, `node tests/web/schedule-model.test.mjs` → PASS.**
- [ ] **Step 6: Commit** `fix: treat a Win+L locked session as locked, add project 3 scaffolding`

### Task 2: Minutes actually taken, and translated errors

**Files:** per the File Map.

**Interfaces:**
- `BonusGrantResult(int TotalBonusMinutes, TimeOnly? ScheduleEndExtendedTo, int TakenMinutes = 0)`. `Apply` fills `TakenMinutes` when taking: `ChildStatus.Total` before minus after; without a limit, `max(0, old bonus) − new bonus`. 0 when granting.
- `POST /api/admin/grant` adds `takenMinutes`. The event reads `Web Admin took -{takenMinutes}m` and is not logged when it is 0.
- `home.js`: toast uses `result.takenMinutes`; 0 → new key `admin.home.take_none` (`Tidak ada waktu yang bisa diambil dari {user}` / `{user} has no time left to take`).
- Every `BadRequest` in `POST /api/request` becomes `ApiError.Result` with the matching `request.*` code (`request.limit_reached` passes `new { max }`). The `error` text stays as today.
- `request.js` failure text: `data.code` → `t('error.' + data.code, data.args)`, falling back to `failKey` when `t` returns the key itself. This replaces the Indonesian-only rule.
- i18n: `error.request.*` for all eight codes, in both files.

- [ ] **Step 1: Write the failing test** in `Phase3/LeftoverChecks.cs`:

```csharp
var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7001", "TakeKid", true);
var noon = DateTime.Today.AddHours(12);
var day = DateOnly.FromDateTime(noon);
LimitRepository.Upsert(new LimitConfig { UserId = kid.Id, DailyMinutes = 120, ScheduleStart = new TimeOnly(8, 0), ScheduleEnd = new TimeOnly(22, 0) });
UsageRepository.SetUsage(kid.Id, day, 115);
Debug.Assert(BonusGrant.Take(kid.Id, 15, noon).TakenMinutes == 5, "Only the 5 minutes left are taken");
Debug.Assert(BonusGrant.Take(kid.Id, 15, noon).TakenMinutes == 0, "Nothing left to take");
Debug.Assert(BonusGrant.Grant(kid.Id, 30, noon).TakenMinutes == 0, "Granting takes nothing");
Debug.Assert(BonusGrant.Take(kid.Id, 15, noon).TakenMinutes == 15, "A full take");
Console.WriteLine("✅ Taken Minutes Passed.");
```

- [ ] **Step 2: Run → compile failure** (`TakenMinutes`).
- [ ] **Step 3: Implement** Core, then the endpoint, toast, error codes and keys.
- [ ] **Step 4: Gates → PASS** (tests, build, JS syntax).
- [ ] **Step 5: Commit** `fix: report the minutes actually taken and translate request errors`

### Task 3: Turn rules, storage and settings

**Files:** per the File Map.

**Interfaces (produced; Tasks 6–8 use these):**

```csharp
namespace ParentalControl.Core.Turns;
public enum TurnStatus { ASKING, ESCALATED, COUNTDOWN, HANDOVER, DECLINED, CANCELLED, DONE }
public sealed class TurnRequest {
  int Id; int RequesterId; int HolderId; TurnStatus Status; DateTime CreatedAt; DateTime AnswerBy;
  DateTime? LockAt; DateTime? IdleSince; DateTime? ResolvedAt;
  string? DecidedBy;        // "schedule" | "holder" | "admin"
  string? EscalationReason; // "refused" | "no_answer"
  string? DeclineReason; bool Notified; bool Warned; }   // all get/set
public sealed record Slot(bool CanUse, TimeOnly Start);
public static class TurnRules {
  Slot SlotFor(LimitConfig? limit, UsageRecord? usage, TimeOnly now); // no limit → (true, 00:00)
  Slot SlotNow(int userId, DateTime now);                             // reads the repositories
  bool IsRequesterSlot(Slot requester, Slot holder); }                // requester.CanUse && (!holder.CanUse || requester.Start > holder.Start)
public enum TurnEffectKind { Escalated, WarnHolder, LockHolder }
public sealed record TurnEffect(TurnEffectKind Kind, TurnRequest Request);
public sealed record TurnCreateResult(TurnRequest? Request, string? ErrorCode);
public sealed record TurnBoard(int? NowUserId, int? NextUserId, TimeOnly? NextAt);
public static class TurnService {
  TurnCreateResult Create(int requesterId, int? activeUserId, DateTime now);
  bool Answer(int id, int holderId, string answer, DateTime now);   // "5" | "15" | "later"; only from ASKING
  bool Decide(int id, string action, int? minutes, string? reason, DateTime now, bool cancelCountdown = false); // "approve" | "decline" | "release"
  bool Cancel(int id, int requesterId, DateTime now);
  IReadOnlyList<TurnEffect> Tick(int? activeUserId, DateTime now);
  int? HeldBy(int userId, DateTime now);   // requester id while userId is held today
  TurnBoard Board(int? activeUserId, DateTime now); }
```

- `activeUserId` is the account using the console unlocked, or null.
- `TurnRequestRepository`: `Add`, `GetById`, `GetLive()` (ASKING, ESCALATED, COUNTDOWN, HANDOVER, newest first), `LastDeclined(int requesterId)`, `bool TryUpdate(TurnRequest next, TurnStatus expected)` (`UPDATE … WHERE id=@id AND status=@expected`), `DeleteOlderThan(DateOnly)`. **Every** transition goes through `TryUpdate`.
- Table `turn_requests` in the schema block of `DatabaseManager`, `CREATE TABLE IF NOT EXISTS`, one column per property. `UsageMonitorWorker` cleanup is not changed; `Tick` calls `DeleteOlderThan(today − 30)` once per day.
- `SettingsRepository.KeyTurnWrapUpMinutes = "turn_wrapup_minutes"`, `int GetTurnWrapUpMinutes()` (default 10, clamp 1–60). `SettingsInput` accepts `turnWrapUpMinutes` whole number 1–60.
- `EventType` appends `TURN_REQUESTED`, `TURN_ESCALATED`, `TURN_PASSED`.

**Create** checks in this order and returns the first failing code: requester not a restricted child → `turn.unknown_child`; `activeUserId` null → `turn.no_holder`; holder not restricted → `turn.holder_not_child`; same → `turn.same_child`; requester cannot use → `turn.not_your_time`; a request in ASKING/ESCALATED/COUNTDOWN exists → `turn.already_open`; this requester's last decline < 15 min ago → `turn.cooldown`. Requester's slot → `COUNTDOWN`, `DecidedBy="schedule"`, `LockAt = now + wrap-up`; else `ASKING`, `AnswerBy = now + 5 min`.

**Decide:** approve from ASKING/ESCALATED → COUNTDOWN with `LockAt = now + (minutes ?? wrap-up)`, minutes 0–60; decline from ASKING/ESCALATED → DECLINED, from COUNTDOWN only with `cancelCountdown` (so a late decline after an approve changes nothing); release from HANDOVER → DONE. **Cancel:** from ASKING/ESCALATED/COUNTDOWN, by the requester only → CANCELLED.

**Tick**, for each live row (the first matching branch only, so a row emits at most one effect per tick):

```
created on an earlier day                     -> DONE
ASKING | ESCALATED:
  requester cannot use                        -> CANCELLED
  active is not null and not the holder       -> DONE            (someone else has the PC; no hold)
  ASKING and now >= AnswerBy                  -> ESCALATED, reason "no_answer"
  ESCALATED and not Notified                  -> Notified = true, emit Escalated
COUNTDOWN:
  requester cannot use                        -> CANCELLED
  active != holder (including null)           -> HANDOVER        (turn passes at once)
  now >= LockAt                               -> HANDOVER, emit LockHolder
  not Warned and LockAt - now <= 60 s         -> Warned = true, emit WarnHolder
HANDOVER:
  requester cannot use                        -> DONE
  active == requester                         -> IdleSince = null
  else IdleSince ??= now; now - IdleSince >= 10 min -> DONE
  still HANDOVER and active == holder         -> emit LockHolder
a row entering HANDOVER closes every other HANDOVER row (DONE)
```

An `ESCALATED` row made by `Answer(..., "later")` is notified by the next tick.

**Board:** now = `activeUserId` if it is a restricted child. Next = requester of the ASKING/ESCALATED/COUNTDOWN row (`NextAt = LockAt`); else, among the other restricted children with a limit and minutes left, the one whose window starts soonest after `now` today (`NextAt = start`); else null.

- [ ] **Step 1: Write the failing tests** in `Phase3/TurnChecks.cs`. Helpers: `Kid(name, start, end, minutes = 600)` creates a restricted user with that base limit; `Fresh()` deletes all turn rows; `t` = today at 15:30.

```csharp
Slot S(bool use, int h) => new(use, new TimeOnly(h, 0));
Debug.Assert(TurnRules.IsRequesterSlot(S(true, 15), S(true, 13)), "Later start owns the slot");
Debug.Assert(!TurnRules.IsRequesterSlot(S(true, 8), S(true, 8)), "Identical windows: holder chooses");
Debug.Assert(!TurnRules.IsRequesterSlot(S(true, 8), S(true, 15)), "Holder started later");
Debug.Assert(TurnRules.IsRequesterSlot(S(true, 8), S(false, 15)), "Holder out of time");
Debug.Assert(!TurnRules.IsRequesterSlot(S(false, 15), S(true, 8)), "Requester cannot use");
Debug.Assert(TurnRules.SlotFor(null, null, new TimeOnly(15, 30)) == S(true, 0), "No limit");

var a = Kid("TurnA", "08:00", "22:00"); var b = Kid("TurnB", "08:00", "22:00");
// refusals
Debug.Assert(TurnService.Create(b.Id, null, t).ErrorCode == "turn.no_holder", "PC free");
Debug.Assert(TurnService.Create(a.Id, a.Id, t).ErrorCode == "turn.same_child", "Own turn");
// holder chooses; once only
var r = TurnService.Create(b.Id, a.Id, t).Request!;
Debug.Assert(r.Status == TurnStatus.ASKING && r.AnswerBy == t.AddMinutes(5), "Asking");
Debug.Assert(TurnService.Create(b.Id, a.Id, t).ErrorCode == "turn.already_open", "One at a time");
Debug.Assert(TurnService.Answer(r.Id, a.Id, "later", t.AddMinutes(1)), "Refused once");
Debug.Assert(!TurnService.Answer(r.Id, a.Id, "5", t.AddMinutes(1)), "No second answer");
Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(1)).Single().Kind == TurnEffectKind.Escalated, "Parent told");
Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(2)).Count == 0, "Told once");
Debug.Assert(TurnService.Decide(r.Id, "decline", null, "x", t.AddMinutes(3)), "Parent declines");
Debug.Assert(!TurnService.Decide(r.Id, "approve", 10, null, t.AddMinutes(3)), "First decision wins");
Debug.Assert(TurnService.Create(b.Id, a.Id, t.AddMinutes(10)).ErrorCode == "turn.cooldown", "15 minute cooldown");

// no answer escalates
Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
TurnService.Tick(a.Id, t.AddMinutes(5));
Debug.Assert(TurnRequestRepository.GetById(r.Id)!.EscalationReason == "no_answer", "Timeout");

// accept, warn, lock, hold
Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
TurnService.Answer(r.Id, a.Id, "5", t);
Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(4).AddSeconds(5)).Single().Kind == TurnEffectKind.WarnHolder, "Warn");
Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(4)) == null, "Not held before the lock");
Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(5)).Single().Kind == TurnEffectKind.LockHolder, "Lock");
Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(5)) == b.Id, "Held");
Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(6)).Single().Kind == TurnEffectKind.LockHolder, "Switching back locks again");
TurnService.Tick(b.Id, t.AddMinutes(7));
TurnService.Tick(null, t.AddMinutes(30)); TurnService.Tick(null, t.AddMinutes(39));
Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(39)) == b.Id, "9 minutes away keeps the hold");
TurnService.Tick(null, t.AddMinutes(40));
Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(40)) == null, "10 minutes away ends it");

// holder walks away
Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
TurnService.Tick(null, t.AddMinutes(1));
Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.ASKING, "Locking the screen does not dodge the timer");
TurnService.Answer(r.Id, a.Id, "15", t.AddMinutes(1));
TurnService.Tick(null, t.AddMinutes(2));
Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.HANDOVER, "Leaving early passes the turn");

// restart or sleep past the deadline, and the next day
Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!; TurnService.Answer(r.Id, a.Id, "5", t);
Debug.Assert(TurnService.Tick(a.Id, t.AddHours(2)).Any(e => e.Kind == TurnEffectKind.LockHolder), "Passed deadline locks at once");
TurnService.Tick(a.Id, t.AddDays(1));
Debug.Assert(TurnService.HeldBy(a.Id, t.AddDays(1)) == null, "Nothing carries over");

// requester's slot: forced
Fresh();
var early = Kid("TurnEarly", "13:00", "18:00"); var late = Kid("TurnLate", "15:00", "20:00");
r = TurnService.Create(late.Id, early.Id, t).Request!;
Debug.Assert(r.Status == TurnStatus.COUNTDOWN && r.DecidedBy == "schedule" && r.LockAt == t.AddMinutes(10), "Wrap-up only");
Debug.Assert(!TurnService.Answer(r.Id, early.Id, "later", t), "No refusing");
var board = TurnService.Board(early.Id, t);
Debug.Assert(board.NowUserId == early.Id && board.NextUserId == late.Id && board.NextAt == TimeOnly.FromDateTime(t.AddMinutes(10)), "Board");

Debug.Assert(SettingsRepository.GetTurnWrapUpMinutes() == 10, "Default wrap-up");
foreach (var (json, ok) in new[] { ("""{"turnWrapUpMinutes":1}""", true), ("""{"turnWrapUpMinutes":0}""", false), ("""{"turnWrapUpMinutes":61}""", false) })
    Debug.Assert(SettingsInput.TryApply(JsonDocument.Parse(json).RootElement, out _) == ok, json);
Console.WriteLine("✅ Turn Rules Passed.");
```

- [ ] **Step 2: Run → compile failure.**
- [ ] **Step 3: Implement** the model, rules, repository, schema, service and settings. Delete the test users and turn rows at the end of `Run()`.
- [ ] **Step 4: Gates → PASS.**
- [ ] **Step 5: Commit** `feat: turn-taking rules and storage`

### Task 4: Frequently used apps

**Files:** per the File Map.

**Interfaces:**
- `record AppRank(string ProcessName, string WindowTitle, int Minutes7, int Minutes30, DateOnly LastUsed)`; `AppUsageRepository.GetRanking(int userId, DateOnly today)`. 7 days = `today−6..today`, 30 = `today−29..today`; group by `lower(process_name)`; name and title come from the newest row; ordered by `Minutes30` descending.
- `GET /api/admin/apps?userId=` (auth) → `{ apps: [{ processName, windowTitle, minutes7, minutes30, lastUsed }] }`; bad `userId` → 400.
- `activity.js`: card `admin.apps.title` (`Aplikasi yang sering dipakai` / `Frequently used apps`) between the charts and the events. Shown for the selected child, or the only child; with "all" and several children it shows `admin.apps.pick_child`. Chips 7 / 30 days (default 30) re-sort client-side. Each row: name, title on a second line, both totals (`formatDuration`), `dateLabel(lastUsed)`. Apps with 0 minutes in the chosen period are hidden. Show 15 rows, then "show all". Footnote `admin.apps.note`: foreground time only, last 30 days. The card keeps its own load and is not rebuilt by the 10 s poll unless the answer changed.

- [ ] **Step 1: Write the failing test** in `Phase3/AppRankChecks.cs`:

```csharp
var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7002", "AppKid", true);
var today = DateOnly.FromDateTime(DateTime.Now);
AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-20), "RobloxPlayerBeta", "Old title", 300);
AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-6), "chrome", "A", 40);
AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-7), "chrome", "B", 5);
AppUsageRepository.AddMinutes(kid.Id, today, "Chrome", "Newest", 10);
AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-30), "ancient", "", 999);
var ranks = AppUsageRepository.GetRanking(kid.Id, today);
Debug.Assert(ranks.Count == 2, "Case merged; day 31 excluded");
Debug.Assert(ranks[0].ProcessName == "RobloxPlayerBeta" && ranks[0] is { Minutes7: 0, Minutes30: 300 } && ranks[0].LastUsed == today.AddDays(-20), "Unused this week");
Debug.Assert(ranks[1] is { Minutes7: 50, Minutes30: 55, WindowTitle: "Newest" } && ranks[1].LastUsed == today, "Windows of 7 and 30 days");
Console.WriteLine("✅ App Ranking Passed.");
```

- [ ] **Step 2: Run → compile failure.**
- [ ] **Step 3: Implement** repository, endpoint, card and keys. Load the `dataviz` skill only if you add bars.
- [ ] **Step 4: Gates → PASS.**
- [ ] **Step 5: Commit** `feat(web): list each child's most used apps`

### Task 5: Exceptions on a dated calendar, presets and overlap highlight

**Skills:** `ui-ux-pro-max`, `mobile-native`.

**Files:** per the File Map.

**Interfaces:**
- `ScheduleExceptionRepository.UpsertRange(int userId, DateOnly from, DateOnly to, int minutes, TimeOnly start, TimeOnly end)` → days written, one transaction, clears today's extension when today is inside; `DeleteRange(int userId, DateOnly from, DateOnly to)` → rows removed.
- `ScheduleEndpoints` (auth, errors through `ApiError`): `POST /api/admin/schedule-exception/range` `{ userId, from, to, dailyMinutes, scheduleStart, scheduleEnd }` (`exception.bad_date` when `from` < today or `to` < `from`; `exception.range` over 92 days; `exception.bad_window`; `exception.bad_minutes`); `DELETE /api/admin/schedule-exception/range?userId=&from=&to=`; `GET /api/admin/schedule/siblings?userId=` → `{ siblings: [{ username, days: [{ dayOfWeek, scheduleStart, scheduleEnd }] }] }` for other restricted children that have a limit or custom days (weekly values only, no exceptions).
- `schedule-model.js` (pure, still imports nothing):
  - `effectiveFor(schedule, iso)` → `{ dailyMinutes, scheduleStart, scheduleEnd, exceptionId }` from the `GET /api/admin/schedule` answer.
  - `untilPreset(day, { usedMinutes, totalAllowed }, now, end)` → values or `null` when `end <= now` or `end <= day.scheduleStart`; `bonus = totalAllowed − day.dailyMinutes`, `dailyMinutes = clamp(max(day.dailyMinutes, usedMinutes + (end − max(now, start)) − bonus), 1, 1440)`.
  - `holidayValues(schedule)` → the Saturday weekly values; without any limit, the `weekend` preset.
  - `overlaps(day, siblings)` → `[{ username, start, end }]`, the intersection; touching ends do not overlap.
  - `groupExceptions(list)` → `[{ from, to, dailyMinutes, scheduleStart, scheduleEnd, ids }]`, merging consecutive dates with equal values.
- `exception-sheet.js`: `openExceptionSheet({ userId, date, values, existingId?, onSaved })`, built on `openSheet` and `runAction`.
- Jadwal tab: preset row, then the dated week (today + 6, "next"/"previous" by 7 days, never before today), each row a button opening the sheet. The weekly "edit" button stays.
- Editor: the inline add form is removed; the section lists `groupExceptions` (ranges delete through the range route, after `confirmSheet`) and "add" opens the sheet with **today**. `intent.addException` opens the sheet. Each day row shows `admin.editor.overlap` (`Bertabrakan dengan {user} {start}–{end}` / `Overlaps {user} {start}–{end}`) from the draft, with the warning colour and text, not colour alone.
- Range preset: sheet with from (today), to, and the three values from `holidayValues`; when the range holds existing exceptions, `confirmSheet` states how many are replaced.
- `request.js`: `date.value = state.today`.

- [ ] **Step 1: Write the failing tests.** In `schedule-model.test.mjs`:

```js
const day = { dailyMinutes: 120, scheduleStart: '08:00', scheduleEnd: '17:00' };
assert.equal(model.untilPreset(day, { usedMinutes: 100, totalAllowed: 120 }, '16:00', '21:00').dailyMinutes, 400);
assert.equal(model.untilPreset(day, { usedMinutes: 0, totalAllowed: 120 }, '16:00', '16:30').dailyMinutes, 120);
assert.equal(model.untilPreset(day, { usedMinutes: 100, totalAllowed: 150 }, '16:00', '21:00').dailyMinutes, 370);
assert.equal(model.untilPreset(day, { usedMinutes: 0, totalAllowed: 120 }, '07:00', '10:00').dailyMinutes, 120);
assert.equal(model.untilPreset(day, { usedMinutes: 0, totalAllowed: 120 }, '16:00', '16:00'), null);

const siblings = [{ username: 'B', days: [{ dayOfWeek: 1, scheduleStart: '15:00', scheduleEnd: '20:00' }] }];
assert.deepEqual(model.overlaps({ dayOfWeek: 1, ...day }, siblings), [{ username: 'B', start: '15:00', end: '17:00' }]);
assert.deepEqual(model.overlaps({ dayOfWeek: 1, ...day, scheduleEnd: '15:00' }, siblings), []);

const v = { dailyMinutes: 240, scheduleStart: '08:00', scheduleEnd: '22:00' };
const groups = model.groupExceptions([
  { id: 1, date: '2026-12-31', ...v }, { id: 2, date: '2027-01-01', ...v }, { id: 3, date: '2027-01-03', ...v }]);
assert.deepEqual(groups.map(g => [g.from, g.to, g.ids]), [['2026-12-31', '2027-01-01', [1, 2]], ['2027-01-03', '2027-01-03', [3]]]);

const schedule = {
  hasLimit: true, days: [{ dayOfWeek: 4, ...day }, { dayOfWeek: 6, ...v }],
  upcomingExceptions: [{ id: 9, date: '2026-12-31', dailyMinutes: 60, scheduleStart: '09:00', scheduleEnd: '10:00' }]
};
assert.equal(model.effectiveFor(schedule, '2026-12-31').exceptionId, 9);   // a Thursday
assert.equal(model.effectiveFor(schedule, '2026-12-24').dailyMinutes, 120);
assert.equal(model.holidayValues(schedule).dailyMinutes, 240);
```

In `Phase3/ExceptionChecks.cs`:

```csharp
var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7003", "HolidayKid", true);
var today = DateOnly.FromDateTime(DateTime.Now);
var end = new DateOnly(today.Year + 1, 1, 3);
UsageRepository.SetBonusAndExtension(kid.Id, today, 30, new TimeOnly(23, 0));
ScheduleExceptionRepository.UpsertRange(kid.Id, today, today.AddDays(1), 60, new TimeOnly(9, 0), new TimeOnly(10, 0));
UsageRepository.SetBonusAndExtension(kid.Id, today, 30, new TimeOnly(23, 0));
var written = ScheduleExceptionRepository.UpsertRange(kid.Id, today, end, 240, new TimeOnly(8, 0), new TimeOnly(22, 0));
var all = ScheduleExceptionRepository.GetUpcomingForUser(kid.Id, today);
Debug.Assert(written == end.DayNumber - today.DayNumber + 1 && all.Count == written && all.All(e => e.DailyMinutes == 240), "Replaced, one per day");
Debug.Assert(UsageRepository.GetUsage(kid.Id, today)!.ScheduleEndExtended == null, "Old extension cleared");
Debug.Assert(ScheduleExceptionRepository.DeleteRange(kid.Id, today, today.AddDays(1)) == 2, "Range delete");
var portal = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "src/ParentalControl.Service/wwwroot/js/request.js"));
Debug.Assert(portal.Contains("date.value = state.today"), "Portal defaults to today");
Console.WriteLine("✅ Schedule Exception Range Passed.");
```

- [ ] **Step 2: Run both → FAIL.**
- [ ] **Step 3: Implement** model, repository, endpoints.
- [ ] **Step 4: Implement** the sheet, calendar, editor changes and portal default; keys under `admin.sched.*`, `admin.editor.*`, `error.exception.*`. Remove keys the old form no longer uses.
- [ ] **Step 5: Gates → PASS.** Open the Jadwal tab in a console-mode service on a scratch data folder at 390 px and desktop, both themes.
- [ ] **Step 6: Commit** `feat(web): exceptions on a dated calendar with presets and overlap highlight`

### Task 6: Turns in the service, API and Telegram

**Files:** per the File Map.

**Interfaces:**
- Consumes Task 3.
- `SessionTracker.GetConsoleUser()` → `User?`: the user of `GetConsoleSession()` when it is not locked.
- `TurnWorker : BackgroundService`, 5 s, registered in `Program.cs`, skips while `!IsAwake`. Effects: `LockHolder` → lock every session of the holder in `SessionManager.GetUnlockedSessions()` (`SessionManager.LockSession` + `OnSessionLock(id, "Turn passed to {name}")`), log `TURN_PASSED` once per request; `WarnHolder` → `NotificationManager.SendMessage(…, timeoutSeconds: 30)` with `PopupText.TurnWarning(lang, requester)`; `Escalated` → log `TURN_ESCALATED`, send Telegram.
- Hold: in `OnSessionUnlock`, `TurnService.HeldBy` joins curfew and limit as a rejection reason, with `PopupText.TurnHeld(lang, requester)` and the same re-lock path; in `OnUserLogon`, the same denial and `ForceLogoff` as an expired child. Held applies to restricted users only.
- `TurnEndpoints`:
  - `GET /api/turn/state?user=` (`no-store`) → `{ children: [name], me, holder, next, nextAt, canAsk, code, request: { id, status, lockSeconds, answerSeconds, holder, declineReason } | null }`. `request` is this child's newest of today. Unknown `user` → `me: null`, `code: "turn.unknown_child"`.
  - `POST /api/turn` `{ username }`; `POST /api/turn/cancel` `{ username, requestId }`. Refusals use the `turn.*` code with an Indonesian `error`; `turn.gone` → 409. Create logs `TURN_REQUESTED`.
  - `POST /api/agent/turn/respond` `{ username, requestId, answer }`: 403 unless `IPAddress.IsLoopback(RemoteIpAddress)`; 409 `turn.gone` when `Answer` is false.
  - `POST /api/admin/turn/resolve` `{ requestId, action, minutes?, reason?, cancelCountdown? }` (auth): 400 bad action, 404 unknown id, 409 when `Decide` is false. Decline reason trimmed to 200.
- `WebServerHost`: `/api/agent/status` adds, for restricted users, `turn: { id, status, requester, forced, answerSeconds, lockSeconds } | null` (only the holder's ASKING or COUNTDOWN row) and `turnBoard: { now, next, nextAt } | null` (null with fewer than two children), and clamps `remainingSeconds` to `lockSeconds`. Dashboard adds `turn: { now, next, nextAt }` and `turns: [{ id, status, requester, holder, escalationReason, createdAt, lockAt }]` (live rows). `GET /api/admin/settings` adds `turnWrapUpMinutes`.
- Telegram: `static (string Text, object Keyboard) BuildTurnEscalation(int requestId, string requester, string holder, string reason, int wrapUp, string lang)` with callbacks `turn_ok:{id}:{wrapUp}` and `turn_no:{id}:0`, handled **before** the grace-request lookup; a lost race answers "already decided". Send failure → `PendingNotificationRepository.Enqueue("TURN_ESCALATED", { requestId }, time)`; replay drops the item unless the row is still `ESCALATED`.

- [ ] **Step 1: Write the failing test** in `Phase3/TurnApiChecks.cs`:

```csharp
var (text, keyboard) = TelegramBotService.BuildTurnEscalation(7, "Adik", "Kakak", "refused", 10, "id");
var json = JsonSerializer.Serialize(keyboard);
Debug.Assert(text.Contains("Adik") && text.Contains("Kakak") && json.Contains("turn_ok:7:10") && json.Contains("turn_no:7:0"), "Escalation message");
var src = TestPaths.RepoRoot() + "/src/ParentalControl.Service/";
var endpoints = File.ReadAllText(src + "Web/TurnEndpoints.cs");
var tracker = File.ReadAllText(src + "SessionTracker.cs");
Debug.Assert(endpoints.Contains("IPAddress.IsLoopback"), "Only this PC answers for the holder");
Debug.Assert(Regex.Matches(tracker, @"TurnService\.HeldBy").Count >= 2, "Hold applies to unlock and sign-in");
Debug.Assert(File.ReadAllText(src + "Program.cs").Contains("AddHostedService<TurnWorker>"), "Worker registered");
Console.WriteLine("✅ Turn Service Wiring Passed.");
```

- [ ] **Step 2: Run → compile failure.**
- [ ] **Step 3: Implement** tracker, worker, endpoints, status and dashboard fields, popups, Telegram.
- [ ] **Step 4: Smoke the API** on a scratch data folder in console mode, port 5099 (`PARENTAL_CONTROL_WEB_PORT=5099`), without a child at the console: `curl "http://127.0.0.1:5099/api/turn/state?user=nobody"` → `"code":"turn.unknown_child"`. Do not lock any real session.
- [ ] **Step 5: Gates → PASS. Commit** `feat: enforce turns, with agent, portal, admin and Telegram routes`

### Task 7: Agent popup and widget line

**Skills:** `ui-ux-pro-max`, `emil-design-eng`.

**Files:** per the File Map.

**Interfaces:**
- DTOs in `AgentController.cs`: `TurnDto(int id, string status, string requester, bool forced, int answerSeconds, int lockSeconds)`, `TurnBoardDto(string? now, string? next, string? nextAt)`, as `turn` and `turnBoard` on `AgentStatusResponse`.
- `TurnDialogWindow(TurnDto turn, Action<string> onAnswer)`, styled like `PromptDialogWindow`, topmost, `ThemeManager.Attach`. `ASKING`: three buttons posting `"5"`, `"15"`, `"later"` to `ServiceUrl.Api("turn/respond")` with `username` and `requestId`, and a countdown. Forced `COUNTDOWN`: countdown and one button that only closes. Closing or timing out posts nothing.
- Controller: show once per `(id, status)`; close the dialog when `turn` is null or its status changed. A non-forced `COUNTDOWN` shows no dialog.
- Widget: a line under the countdown, hidden when `turnBoard` is null: `agent.turn.board`, or `agent.turn.board_none` when nobody is next. Expanded height grows to fit; update the `192` in `PositionAtCorner` to match.
- Strings (both dictionaries): `agent.turn.title` ({0} minta giliran / {0} wants a turn), `agent.turn.yes5` (Oke, 5 menit lagi / OK, 5 more minutes), `agent.turn.yes15` (Oke, 15 menit lagi / OK, 15 more minutes), `agent.turn.later` (Nanti dulu / Not now), `agent.turn.answer_in` (Jawab dalam {0} / Answer within {0}), `agent.turn.forced_title` (Giliran {0} / {0}'s turn), `agent.turn.forced_body` (Selesaikan dulu. Layar dikunci dalam {0}. / Wrap up. The screen locks in {0}.), `agent.turn.ok` (Mengerti / Got it), `agent.turn.board` (Sekarang: {0} · Berikutnya: {1} / Now: {0} · Next: {1}), `agent.turn.board_none` (Sekarang: {0} / Now: {0}).

- [ ] **Step 1: Add the failing smoke cases:** `turn-asking`, `turn-forced` in `DialogCases.cs` (requester name 30 characters long); `widget-turn` in `WidgetCases.cs`. Run the UI gate → compile failure.
- [ ] **Step 2: Implement** the DTOs, dialog, widget line and strings.
- [ ] **Step 3: Tests, build, UI gate → PASS.** Check the PNGs in both themes and languages: no clipping, all three buttons readable.
- [ ] **Step 4: Commit** `feat(agent): answer turn requests and show whose turn it is`

### Task 8: Turns on the web

**Skills:** `ui-ux-pro-max`, `mobile-native`, `break-ui`.

**Files:** per the File Map.

**Interfaces:**
- Consumes Task 6's routes.
- `js/request-turn.js`: `initTurn(root, { children, initialUser })`; a third portal tab `request.turn.tab` (`Minta giliran` / `Ask for a turn`), hidden with fewer than two children. "Saya:" chips stored in `localStorage` `pc.me` (try/catch); nothing preselected unless stored or in `?user=`. Polls `GET /api/turn/state` every 5 s while the tab is open or a request is live. Shows holder, next, the request's state (waiting for sibling / sent to parent / locks in mm:ss / your turn, sign in now / declined with reason), "ask" and "cancel". Refusals show `error.turn.*`. Not disabled by offline or the daily limit.
- `createRequestCard`: accepts `requestType: 'turn'` with `holder` and `escalationReason`; body `component.request.turn_refused` (`{user} minta giliran. {holder} bilang nanti dulu.` / `{user} asked for a turn. {holder} said not now.`) or `component.request.turn_no_answer`; no "give 15"; approve calls `onApprove(requestedMinutes)`, which Beranda fills from `store.settings.turnWrapUpMinutes`.
- Beranda: strip `admin.turn.board` above the child cards (two or more children); a card per `ESCALATED` row, approve → `{ action: 'approve' }`, decline → the existing `openDeclineSheet` then `{ action: 'decline', reason }`; busy keys `turn:{id}`. `COUNTDOWN` row: "locks at {time}" with cancel (`decline` with `cancelCountdown: true`). `HANDOVER` row: "{holder} is waiting" with `admin.turn.release`. `EVENT_KEYS` gains `turn_requested`, `turn_escalated`, `turn_passed`.
- Pengaturan: number field `admin.set.turn_wrapup` in the limits card, 1–60, saved with the other fields.
- Keys: `request.turn.*`, `error.turn.*` (all eight), `component.request.turn_*`, `admin.turn.*`, `admin.event.turn_*`, `admin.set.turn_wrapup*`.

- [ ] **Step 1: Add the failing test** at the end of `Phase3/TurnApiChecks.cs`:

```csharp
var www = TestPaths.RepoRoot() + "/src/ParentalControl.Service/wwwroot/";
Debug.Assert(File.ReadAllText(www + "js/request-turn.js").Contains("pc.me"), "Portal asks who is asking");
Debug.Assert(File.ReadAllText(www + "js/components/request-card.js").Contains("'turn'"), "Card reused for turns");
Debug.Assert(File.ReadAllText(www + "js/admin/tabs/home.js").Contains("/api/admin/turn/resolve"), "Parent can decide");
Debug.Assert(File.ReadAllText(www + "js/admin/tabs/settings.js").Contains("turnWrapUpMinutes"), "Wrap-up setting");
```

- [ ] **Step 2: Run → FAIL.**
- [ ] **Step 3: Implement** portal, then card, Beranda and settings.
- [ ] **Step 4:** Worst case with `break-ui`: 5 children, 30-character names, 200-character decline reason, 390 px, both themes and languages.
- [ ] **Step 5: Gates → PASS. Commit** `feat(web): ask for a turn and decide escalated turns`

### Task 9: Guards and docs

**Files:** per the File Map.

- [ ] **Step 1: Write the checks** in `Phase3/GuardChecks3.cs`:

```csharp
var root = TestPaths.RepoRoot();
foreach (var lang in new[] { "id", "en" })
{
    var keys = JsonDocument.Parse(File.ReadAllText($"{root}/src/ParentalControl.Service/wwwroot/i18n/{lang}.json")).RootElement;
    foreach (var f in typeof(ErrorCodes).GetFields())
        Debug.Assert(keys.TryGetProperty("error." + (string)f.GetValue(null)!, out _), $"{lang}: no text for {f.GetValue(null)}");
}
var web = string.Join("\n", Directory.EnumerateFiles($"{root}/src/ParentalControl.Service/wwwroot/js", "*.js", SearchOption.AllDirectories).Select(File.ReadAllText));
Debug.Assert(!web.Contains("value: localIso(1)") && !web.Contains("addDays(state.today, 1)"), "No tomorrow default");
Console.WriteLine("✅ Project 3 Guards Passed.");
```

- [ ] **Step 2: Run, fix what it flags.**
- [ ] **Step 3: Update `README.md`** (exceptions and presets, turns and how a child asks, the apps list and what it counts) and `CONTEXT.md` (add **Turn Request**, **Holder**, **Turn Hold**, **Wrap-up Time**).
- [ ] **Step 4: All gates → PASS. Commit** `test: guard project 3 rules, describe turns`
- [ ] **Step 5: Hand the manual checklist to the user.** Do not tick it.

---

## Manual checklist for the user

Needs a test PC with two standard child accounts (here K = Kakak, A = Adik), a phone on the same Wi-Fi, and a Telegram bot. Run the build in console mode with a scratch `PARENTAL_CONTROL_DATA_DIR` after stopping the installed service, or install on the test PC.

**Lock state (check before and after, decision 8)**
- [ ] L1. As K (a child with a limit) note the used minutes on web Beranda, press `Win+L`, leave the lock screen up (do not switch user) and watch from the phone for 5 minutes: K shows as locked within 60 s and stays locked, and used minutes rise by at most 1. On the `main` build (the "before") K shows as in use again within 60 s and the minutes keep rising.
- [ ] L2. Unlock K with the password: within 60 s K shows as in use, and the minutes rise again.
- [ ] L3. Repeat L1 with "Switch user" in place of `Win+L`: the same result.
- [ ] L4. With K on the `Win+L` screen, give K extra time from the web, then within 15 s unlock: note whether the popup showed on the lock screen, after unlock, or not at all. Repeat with a declined request from Telegram.
- [ ] L5. With K on the `Win+L` screen, send a message from the web and one with `/ask` (K is in the `/ask` list), unlock within 2 minutes: the message dialog is there and the answer reaches the parent. Left longer, it reports a timeout.
- [ ] L6. With K on the `Win+L` screen, ask for a screen capture on the web and with `/capture K`: both say the session is locked or not active.
- [ ] L7. Let K's time run out while on the `Win+L` screen, then unlock: K is told and locked again.

**Turns**
- [ ] T1. Same windows for both. K is playing. On the phone, open `/request`, choose A, ask: K gets the popup with three choices.
- [ ] T2. K picks "5 menit lagi": the widget counts down 5 minutes, a Windows warning appears 1 minute before, the screen locks, A can sign in.
- [ ] T3. During T2 repeat with a full-screen game on one monitor: is the popup visible? Note what happens.
- [ ] T4. After the lock K switches back and enters the password: locked again with the "A's turn" message. Same after K signs out and in.
- [ ] T5. K picks "Nanti dulu": the card appears on web Beranda and in Telegram. Approve from one: the other says already decided.
- [ ] T6. K ignores the popup for 5 minutes: it escalates. Decline with a reason: A's phone shows it; asking again within 15 minutes is refused.
- [ ] T7. K 13:00–18:00, A 15:00–20:00, after 15:00: A asks, K gets only the 10-minute notice, no refusal.
- [ ] T8. A uses the PC then signs out; after 10 minutes K can sign in again. Also: "release" on the web lets K in at once.
- [ ] T9. Restart the PC during a countdown: after sign-in K is still locked at the right time or held.
- [ ] T10. With no internet, ask for a turn: popup works; the Telegram message arrives after reconnecting only if still undecided.
- [ ] T11. From the phone, nobody signed in: the portal says the PC is free.

**Schedule and apps**
- [ ] S1. "Hari ini sampai jam 21:00" near the end of K's window: K can use the PC until 21:00.
- [ ] S2. "Besok libur" gives tomorrow the Saturday schedule. A two-week holiday range shows as one row and can be removed at once.
- [ ] S3. Tap a calendar date on the phone, change it, remove it. The editor and the child portal default to today.
- [ ] S4. Overlap notes appear in the editor and disappear when the times stop overlapping.
- [ ] S5. Aktivitas: the app list matches what the child really used; 7 and 30 day order differ sensibly; is the process name enough to know which game to uninstall?
- [ ] S6. With 5 minutes left press −15: the toast and the event say 5.
- [ ] S7. Switch the portal to English and trigger a refusal (daily limit): the message is English.
