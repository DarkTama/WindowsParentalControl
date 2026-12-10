# Project 1: Fixes and ports from the ituzlukov fork

Date: 2026-12-10 · Roadmap: Parental Control v2, project 1 of 5

## Intent

Small fixes with the most visible effect for the kids and the admin, mostly ported from
[ituzlukov/WindowsParentalControl](https://github.com/ituzlukov/WindowsParentalControl) (`dev` branch, MIT).
The fork diverged from ours at `821c558`, so everything is ported by hand, not merged.

The main pain: extra time granted to a child does nothing when the schedule window is what stops them.
At 16:50 with a window ending 17:00, "+30" raises the remaining allowance on the admin side, but the
session still locks at 17:00.

## Goals

1. **Bonus extends the window when the window is the binding limit** (fork `f43d08c`).
2. **Detect administrators by SID**, not by the group name "Administrators" (fork `ab7ba16`).
3. **Accept times without a colon**: `2130`, `930`, `21.30` (fork `8d49e91`).
4. **Cap the event log** at the newest 50,000 rows, on top of the existing age-based cleanup (fork `6157539`).
5. **Take time away** (−15 / −30 / −60) from the web admin dashboard.
6. **Credit** the fork author.

## Non-goals

- Telegram −N buttons (our Telegram bot has no manual add-time menu; Telegram is retired later in favour of the family chat).
- Refactoring the ~8 call sites that compute `DailyMinutes + BonusMinutes` by hand.
- Any UI redesign (project 2) or schedule-exception rework (project 3).

## Approaches considered (goal 1)

| Approach | Trade-off | Decision |
|---|---|---|
| **A. Port fork rule**: one `BonusGrant.Grant()`, new column `usage.schedule_end_extended`, applied inside `ScheduleRepository.GetEffectiveLimit` | One migration; every check, warning and display picks it up because all 8 callers go through `GetEffectiveLimit` | **Chosen** |
| B. Auto-create today's schedule exception | No migration, but the admin sees exceptions they never made, and it collides with the exception rework in project 3 | Rejected |

## Design

### 1. BonusGrant (Core)

`BonusGrant.Grant(int userId, int minutes, DateTime now) → BonusGrantResult(int TotalBonusMinutes, TimeOnly? ScheduleEndExtendedTo)`

Rule (same as fork): "+N" gives the user N minutes more than they had left.
- What they had left ends at the earlier of: the window end, and the moment the allowance runs out (now + remaining allowance). If the window already ended, that moment is now.
- That moment moves N minutes later. `bonus_minutes += N`.
- If the new moment is past the window end, today's window end moves to it (stored as `HH:mm` in `usage.schedule_end_extended`). Rounded up to the minute, capped at 23:59. It only ever moves later and applies to that day only.
- Before the window starts: only `bonus_minutes` changes.

Examples: 16:50, window to 17:00, allowance to spare, +30 → until 17:30 · 17:10, already locked, +30 → until 17:40, lockout lifted · 15:00, 60 min allowance left, window to 17:00, +30 → window unchanged.

`ScheduleRepository.GetEffectiveLimit` applies today's `schedule_end_extended` when it is later than the resolved `ScheduleEnd` (after exception / weekly / baseline resolution).

All five grant sites call `BonusGrant.Grant` instead of `UsageRepository.AddBonusMinutes`:
`UserDetailViewModel.cs:132`, `TelegramBotService.cs:354`, `WebServerHost.cs:151`, `:962`, `:1118`.
Messages that confirm a grant mention the new end when it moved ("boleh sampai 17:30").

Migration: `ALTER TABLE usage ADD COLUMN schedule_end_extended TEXT` guarded by `pragma_table_info`, same pattern as `bonus_minutes`.

### 2. Admin by SID

`UserDiscovery.GetAllLocalUsers`: find the group by `new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null)` (`IdentityType.Sid`) instead of the name. Audit other code paths that decide "is admin" by name and switch them too.

### 3. TimeInput

`Core/TimeInput.TryParse(string, out TimeOnly)`: accepts `HH:mm`, `H:mm`, `HHmm`, `Hmm`, `HH.mm`, `HH`; rejects out-of-range. Replaces `TimeOnly.TryParse` in `UserDetailViewModel` (3 sites) and the schedule endpoints in `WebServerHost` (1399, 1451, 1481, 434-435).

### 4. Event log cap

`EventRepository.TrimToNewest(int keep = 50_000)`, called next to `DeleteOlderThan` in `UsageMonitorWorker` cleanup.

### 5. Take time away

`BonusGrant.Take(userId, minutes, now)`: lowers `bonus_minutes` (may go negative so it also cuts into the base allowance), never below "nothing left"; does not move the window earlier than the configured one, but pulls back a previous extension if one exists. Web admin dashboard: −15 / −30 / −60 next to the existing grant buttons, via the existing `/api/admin/grant` endpoint with negative minutes (or a sibling endpoint). Logged as an event.

### 6. Credit

- Each ported commit carries `Co-authored-by: Ihor Tuzlukov <45459438+ituzlukov@users.noreply.github.com>`.
- README gets a short Credits line linking the fork.

## Verification

- Self-check asserts in the existing `tests/ParentalControl.Tests/Program.cs` (Debug.Assert console runner, no new framework) for `BonusGrant` (the three examples above + before-window + 23:59 cap + Take), `TimeInput`, event trim.
- Existing test suite passes; solution builds.
- Manual: grant +30 at a time inside the last minutes of a window; the session stays unlocked past the original end.

## Left to the builder

- Exact wording of grant/take confirmation messages (Indonesian, matching existing presets).
- Whether take-time uses a new endpoint or negative minutes on the existing one.
