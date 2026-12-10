# Project 1: Fork Fixes and Ports Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make granted extra time push back today's schedule end when the window is the binding limit, and port four small fixes from the ituzlukov fork.

**Architecture:** All schedule checks already go through `ScheduleRepository.GetEffectiveLimit` (8 callers), so a per-day `usage.schedule_end_extended` applied there reaches every check, warning and display. A pure `BonusGrant.Compute` holds the rule; `BonusGrant.Grant/Take` do the DB I/O and replace the 5 scattered `AddBonusMinutes` calls.

**Tech Stack:** .NET 8 (net8.0-windows), SQLite via Microsoft.Data.Sqlite, WPF (Admin), ASP.NET Core minimal API (Service web).

**Spec:** `docs/superpowers/specs/2026-12-10-project1-fork-fixes-design.md`

## Global Constraints

- Branch: `feat/project1-fork-fixes`.
- Tests: add asserts to `tests/ParentalControl.Tests/Program.cs` (existing `Debug.Assert` self-check runner, temp DB via `PARENTAL_CONTROL_DATA_DIR`). No new test framework. Run in Debug: `dotnet run --project tests/ParentalControl.Tests -c Debug` → ends with all `✅` lines and exit code 0.
- Build check: `dotnet build ParentalControl.slnx -c Debug` → 0 errors.
- Window extension: rounded up to the minute, capped at 23:59, applies to that date only, only ever later than the configured end.
- Event cap: newest 50,000 rows.
- Ported commits (tasks 1, 2, 4, 5, 6) end with the trailer: `Co-authored-by: Ihor Tuzlukov <45459438+ituzlukov@users.noreply.github.com>`
- User-facing text stays Indonesian, matching existing messages.

## Review Focus

- Grant while the window already ended and the session is locked (17:10, window to 17:00, +30) → allowed until 17:40, and the lockout lifts on the next monitor tick. Test in Task 2.
- Two grants in a row (+30 then +30 at 16:50) → second builds on the first extension: until 18:00. Test in Task 2.
- Grant near midnight (23:50, window to 23:55, +30) → capped at 23:59, no wrap to 00:xx. Test in Task 2.
- Take after an extension (+30 → 17:30, then −15) → end pulls back to 17:15; −60 → back to configured 17:00, never earlier. Test in Task 2.
- Time input "24:00", "2460", "" → rejected, not silently parsed. Test in Task 4.

---

### Task 1: Store and apply today's window extension

**Files:**
- Modify: `src/ParentalControl.Core/Data/DatabaseManager.cs` (migration next to the `bonus_minutes` one, ~line 215)
- Modify: `src/ParentalControl.Core/Models/UsageRecord.cs`
- Modify: `src/ParentalControl.Core/Data/UsageRepository.cs`
- Modify: `src/ParentalControl.Core/Data/ScheduleRepository.cs:8-50`
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Produces:
  - `UsageRecord.ScheduleEndExtended : TimeOnly?`
  - `UsageRepository.SetBonusAndExtension(int userId, DateOnly date, int bonusMinutes, TimeOnly? scheduleEndExtended) : void` (upsert; leaves `minutes_used` untouched)
  - `ScheduleRepository.GetEffectiveLimit(int userId, DayOfWeek day, DateOnly? date = null, bool applyExtension = true) : LimitConfig?`

- [ ] **Step 1: Write the failing test** (after the existing user setup, using the test user)

```csharp
// Window extension
var extDate = DateOnly.FromDateTime(DateTime.Now);
LimitRepository.Upsert(new LimitConfig { UserId = user.Id, DailyMinutes = 120, ScheduleStart = new TimeOnly(8,0), ScheduleEnd = new TimeOnly(17,0) });
UsageRepository.SetBonusAndExtension(user.Id, extDate, 30, new TimeOnly(17,30));
var eff = ScheduleRepository.GetEffectiveLimit(user.Id, extDate.DayOfWeek, extDate)!;
Debug.Assert(eff.ScheduleEnd == new TimeOnly(17,30), "Extension should move effective end");
Debug.Assert(ScheduleRepository.GetEffectiveLimit(user.Id, extDate.DayOfWeek, extDate, applyExtension: false)!.ScheduleEnd == new TimeOnly(17,0), "Base end without extension");
UsageRepository.SetBonusAndExtension(user.Id, extDate, 30, new TimeOnly(16,0));
Debug.Assert(ScheduleRepository.GetEffectiveLimit(user.Id, extDate.DayOfWeek, extDate)!.ScheduleEnd == new TimeOnly(17,0), "Earlier extension is ignored");
Debug.Assert(UsageRepository.GetUsage(user.Id, extDate)!.BonusMinutes == 30, "Bonus stored");
Console.WriteLine("✅ Schedule Extension Verification Passed.");
```

The test user must have no weekly schedule or exception for today (delete them first if earlier checks created any).

- [ ] **Step 2: Run, expect compile failure** (`SetBonusAndExtension` not defined).
- [ ] **Step 3: Implement**: migration `ALTER TABLE usage ADD COLUMN schedule_end_extended TEXT;` guarded by `pragma_table_info` (same pattern as `bonus_minutes`); also add the column to the `CREATE TABLE usage` statement. Read it in the `UsageRecord` mapper (`HH:mm`, null when empty). In `GetEffectiveLimit`, after resolving exception/weekly/baseline, when `applyExtension` and the date's usage has an extension later than `ScheduleEnd`, return the config with `ScheduleEnd` = extension.
- [ ] **Step 4: Run tests, expect all PASS.**
- [ ] **Step 5: Commit** `feat(core): store per-day schedule end extension in usage` + co-author trailer.

---

### Task 2: BonusGrant rule (grant and take)

**Files:**
- Create: `src/ParentalControl.Core/Models/BonusGrant.cs`
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Consumes: Task 1's three members.
- Produces:
  - `record BonusGrantResult(int TotalBonusMinutes, TimeOnly? ScheduleEndExtendedTo)`
  - `static BonusGrantResult BonusGrant.Compute(LimitConfig effective, TimeOnly baseEnd, int minutesUsed, int bonusMinutes, int deltaMinutes, TimeOnly now)` — pure; positive delta = grant, negative = take
  - `static BonusGrantResult BonusGrant.Grant(int userId, int minutes, DateTime now)`
  - `static BonusGrantResult BonusGrant.Take(int userId, int minutes, DateTime now)` (`minutes` positive)

Rule for `Compute` (work in minutes since midnight as `double`, cap 23:59 = 1439):
- Grant (delta N > 0): `remaining = max(0, Daily + bonus − used)`. If `now < Start` → bonus + N, extension unchanged. Else `stopAt = now >= End ? now : min(End, now + remaining)`; `newStop = stopAt + N`; if `newStop > End` → extension = ceil to minute, min 23:59; bonus + N.
- Take (delta −N): bonus' = `max(bonus − N, used − Daily)` but never above current bonus; if an extension exists, extension' = extension − N; if extension' ≤ `baseEnd` → null.
- `ScheduleEndExtendedTo` = resulting extension (null when none). `End` here is `effective.ScheduleEnd` (already includes any extension).

- [ ] **Step 1: Write the failing tests** on `Compute` with `limit = {Daily 120, Start 08:00, End 17:00}`, base end 17:00:

```csharp
LimitConfig L(int endH, int endM) => new() { DailyMinutes = 120, ScheduleStart = new(8,0), ScheduleEnd = new(endH,endM) };
var t = (int h, int m) => new TimeOnly(h, m);
var r = BonusGrant.Compute(L(17,0), t(17,0), 30, 0, 30, t(16,50));
Debug.Assert(r.ScheduleEndExtendedTo == t(17,30) && r.TotalBonusMinutes == 30, "16:50 +30 -> 17:30");
r = BonusGrant.Compute(L(17,0), t(17,0), 30, 0, 30, t(17,10));
Debug.Assert(r.ScheduleEndExtendedTo == t(17,40), "after window +30 -> 17:40");
r = BonusGrant.Compute(L(17,0), t(17,0), 60, 0, 30, t(15,0));
Debug.Assert(r.ScheduleEndExtendedTo == null && r.TotalBonusMinutes == 30, "allowance-bound: window unchanged");
r = BonusGrant.Compute(L(17,30), t(17,0), 30, 30, 30, t(16,50));
Debug.Assert(r.ScheduleEndExtendedTo == t(18,0), "second grant builds on extension");
r = BonusGrant.Compute(L(23,55), t(23,55), 0, 0, 30, t(23,50));
Debug.Assert(r.ScheduleEndExtendedTo == t(23,59), "capped at 23:59");
r = BonusGrant.Compute(L(17,0), t(17,0), 0, 0, 30, t(7,0));
Debug.Assert(r.ScheduleEndExtendedTo == null && r.TotalBonusMinutes == 30, "before window: bonus only");
r = BonusGrant.Compute(L(17,30), t(17,0), 30, 30, -15, t(16,50));
Debug.Assert(r.ScheduleEndExtendedTo == t(17,15) && r.TotalBonusMinutes == 15, "take pulls extension back");
r = BonusGrant.Compute(L(17,30), t(17,0), 30, 30, -60, t(16,50));
Debug.Assert(r.ScheduleEndExtendedTo == null, "take never below configured end");
r = BonusGrant.Compute(L(17,0), t(17,0), 110, 0, -60, t(12,0));
Debug.Assert(r.TotalBonusMinutes == -10, "take floors at nothing left (used - daily)");
Console.WriteLine("✅ BonusGrant Rule Verification Passed.");
```

Plus one DB round-trip: `BonusGrant.Grant(user.Id, 30, today 16:50)` then `GetEffectiveLimit` end == 17:30 (reset usage for today first with `SetBonusAndExtension(user.Id, today, 0, null)`).

- [ ] **Step 2: Run, expect compile failure.**
- [ ] **Step 3: Implement** `Compute`, then `Grant`/`Take`: read `GetEffectiveLimit(..., applyExtension: true)`, base end via `applyExtension: false`, usage via `GetUsage`, call `Compute`, persist via `SetBonusAndExtension`. No limit configured → just add bonus, no extension.
- [ ] **Step 4: Run tests, expect PASS.**
- [ ] **Step 5: Commit** `feat(core): bonus extends the window when the window is what stops the user` + co-author trailer.

---

### Task 3: Route all grants through BonusGrant; take-time in web admin

**Files:**
- Modify: `src/ParentalControl.Admin/ViewModels/UserDetailViewModel.cs:132`
- Modify: `src/ParentalControl.Core/Services/TelegramBotService.cs:354`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs:151, :962, :1118`
- Modify: `src/ParentalControl.Service/Web/Pages/AdminPage.cs` (grant buttons area)
- Modify: `src/ParentalControl.Core/Models/EventType.cs` (add `BONUS_TAKEN`)

**Interfaces:**
- Consumes: `BonusGrant.Grant/Take`, `BonusGrantResult`.
- Produces: `/api/admin/grant` accepts negative `minutes` → `BonusGrant.Take(userId, -minutes, now)`.

- [ ] **Step 1:** Replace each `UsageRepository.AddBonusMinutes(...)` at the 5 sites with `BonusGrant.Grant(userId, minutes, DateTime.Now)`. Where the site sends a confirmation (child notification, Telegram reply, web response), append `" (boleh sampai HH:mm)"` when `ScheduleEndExtendedTo` is not null. `TelegramBotService.cs:354` uses `req.Date`; grant there only when `req.Date` is today, otherwise keep `AddBonusMinutes` (future-dated approval has no "now").
- [ ] **Step 2:** `/api/admin/grant`: `minutes < 0` → `Take`, log `EventType.BONUS_TAKEN` with `"Web Admin took -{n}m"`, no child bonus message. Response JSON includes `scheduleEndExtendedTo` (`"HH:mm"` or null).
- [ ] **Step 3:** AdminPage: add −15 / −30 / −60 buttons beside the existing grant buttons, posting negative minutes; confirm dialog before taking.
- [ ] **Step 4:** `grep -rn "AddBonusMinutes" src --include=*.cs` → only the definition and the future-dated Telegram branch remain. `dotnet build ParentalControl.slnx -c Debug` → 0 errors. Self-check run → PASS.
- [ ] **Step 5: Manual check** (service in console mode): set a test child's window to end 2 minutes from now, grant +30 from web admin → session not locked after the original end; dashboard shows the new end. Then −15 → end moves back 15 minutes.
- [ ] **Step 6: Commit** `feat: route all time grants through BonusGrant and add take-time to web admin` (own work, no trailer).

---

### Task 4: TimeInput parser

**Files:**
- Create: `src/ParentalControl.Core/TimeInput.cs`
- Modify: `src/ParentalControl.Admin/ViewModels/UserDetailViewModel.cs:186, :235, :352-353`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs:434-435, :1399, :1451, :1481`
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Produces: `static bool TimeInput.TryParse(string? text, out TimeOnly time)` in namespace `ParentalControl.Core`.

- [ ] **Step 1: Write the failing test**

```csharp
foreach (var (s, h, m) in new[] { ("21:30",21,30), ("9:05",9,5), ("2130",21,30), ("930",9,30), ("21.30",21,30), ("7",7,0), ("07",7,0), (" 21:30 ",21,30) })
    Debug.Assert(TimeInput.TryParse(s, out var tt) && tt == new TimeOnly(h, m), $"should parse {s}");
foreach (var s in new[] { "", null, "24:00", "2460", "12:60", "abc", "12345", "-1" })
    Debug.Assert(!TimeInput.TryParse(s, out _), $"should reject {s}");
Console.WriteLine("✅ TimeInput Verification Passed.");
```

- [ ] **Step 2: Run, expect compile failure.**
- [ ] **Step 3: Implement**: trim; replace `.` with `:`; with `:` split H/M; digits only: 1–2 digits = hour, 3–4 digits = last two are minutes; range 0–23 / 0–59.
- [ ] **Step 4:** Replace `TimeOnly.TryParse` at the listed sites with `TimeInput.TryParse`. Run self-check → PASS; build → 0 errors.
- [ ] **Step 5: Commit** `feat: accept times without a colon in admin inputs` + co-author trailer.

---

### Task 5: Detect administrators by SID

**Files:**
- Modify: `src/ParentalControl.Admin/Services/UserDiscovery.cs:21`

- [ ] **Step 1:** Replace `GroupPrincipal.FindByIdentity(context, "Administrators")` with `GroupPrincipal.FindByIdentity(context, IdentityType.Sid, new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null).Value)`. (Only name-based admin check in the codebase; verified by grep.)
- [ ] **Step 2:** Build → 0 errors. Manual: open Admin app → admin account still shows "Administrator", child accounts "Standard User".
- [ ] **Step 3: Commit** `fix: detect administrators by SID on localized Windows` + co-author trailer.

---

### Task 6: Cap the event log, credits

**Files:**
- Modify: `src/ParentalControl.Core/Data/EventRepository.cs`
- Modify: `src/ParentalControl.Service/UsageMonitorWorker.cs:213`
- Modify: `README.md` (Credits section)
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Produces: `static int EventRepository.TrimToNewest(int keep = 50_000)` → rows deleted.

- [ ] **Step 1: Write the failing test**: log 5 events for the test SID, `TrimToNewest(3)` → returns ≥ 2, `GetEvents().Count <= 3`, and the newest event's details are still present.
- [ ] **Step 2: Run, expect compile failure.**
- [ ] **Step 3: Implement** `DELETE FROM events WHERE id NOT IN (SELECT id FROM events ORDER BY id DESC LIMIT @keep)`; call it right after `EventRepository.DeleteOlderThan` in `UsageMonitorWorker`, include the count in the existing cleanup log line.
- [ ] **Step 4:** README: add a `## Credits` line: several fixes ported from [ituzlukov/WindowsParentalControl](https://github.com/ituzlukov/WindowsParentalControl) by Ihor Tuzlukov (MIT).
- [ ] **Step 5:** Self-check → PASS; build → 0 errors.
- [ ] **Step 6: Commit** `feat: cap the event log at the newest 50,000 events; credit fork author` + co-author trailer.
