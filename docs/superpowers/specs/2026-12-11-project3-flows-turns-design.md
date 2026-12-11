# Project 3: Schedule exceptions, turns and frequent apps

Date: 2026-12-11 · Roadmap: [Parental Control v2](https://claude.ai/artifact/4L39i9hG1YP3ViMg36GVD9), project 3 of 5 · Builds on `main` (projects 1 and 2 merged)

## Intent

Make three rigid flows usable: giving a child a one-off schedule, two children sharing one PC, and deciding which game to uninstall. Only the parts that work without the VPS (project 4) and the family chat (project 5).

## Goals

1. **Schedule exceptions**: default date is today; quick presets; exceptions shown and edited on a dated week calendar.
2. **Turns between siblings**: "Minta giliran", an answer popup on the PC, forced wrap-up in the requester's slot, escalation to the parent, "who now, who next", overlap highlight in the schedule editor.
3. **Frequently used apps**: per child, ranked by use in the last 7 and 30 days.
4. **Leftovers**: taking time reports the minutes actually taken; server errors the child can hit are translated.

## Non-goals

- Moving time and schedule requests into chat, chat itself, phone linking, push notifications to a phone (projects 4–5). The roadmap's "and on the phone" part of the turn notification waits for them.
- Verifying who is holding the phone. Same trust level as today's time requests.
- A button on the Windows lock or sign-in screen (needs a credential provider).
- Closing the previous child's programs at handover.

## How a shared PC works today

Facts from the code that the turn design depends on:

- **One child uses the console at a time.** `SessionManager.LockSession` is `WTSDisconnectSession`: the screen returns to the Windows sign-in screen and the session stays alive with its programs running. Fast user switching then lets the other child sign in.
- Time is counted only for sessions that are not locked (`SessionTracker.TickAllSessions`).
- An unlock or sign-in is rejected only for curfew or used-up time. So a lock made for a turn can be undone by the child at once. **Turns need their own "held" rule.**
- The session agent runs in each child's own session. It can show a window only to the child in front of the screen.
- `/request` without `?user=` shows the **console** user. On a sibling's phone that is the wrong child, so the turn screen must ask who is asking.
- **Likely bug** (from reading, not run): `SynchronizeSessions` sets `IsLocked` from "disconnected" only. A `Win+L` lock keeps the session connected, so within 60 s the tracker treats it as in use again and keeps counting time. "Who is using the PC" depends on this, so project 3 fixes it by asking Windows for the real lock state (`WTSSessionInfoEx`).

### Where "Minta giliran" can live

| Place | Works? | Why |
|---|---|---|
| Phone portal `/request` | **Yes, chosen** | Reachable from the sibling's phone on the home network while the other child holds the PC |
| The requester's own widget | No | Their session is not on screen. Opening it means switching user, which already takes the PC |
| Windows lock screen | No | Needs a credential provider |
| The holder's widget | Not offered | The holder controls it, and the requester would act inside someone else's account (decision 1) |

Turns arbitrate; they do not stop Windows' own "Switch user". If a child in their own window switches user, they get the PC, as today.

## Design

### 1. Schedule exceptions

- **Default date is today.** The two remaining hard-coded "tomorrow" defaults are the web editor (`schedule-editor.js`) and the child portal (`request.js`). The WPF app no longer edits exceptions, so there is no third place.
- **Week calendar** on the Jadwal tab: seven dated rows starting today, with "next week" / "previous week" paging. Each row shows what applies that date (exception, else weekly day, else standard) and marks exceptions. Tapping a row opens one **exception sheet**: minutes, from, until, save, remove. The values are prefilled with what applies that date.
- The editor page lists exceptions with consecutive identical days shown as one range, and adds through the same sheet.
- **Presets**, above the calendar:

| Preset | Creates |
|---|---|
| Hari ini sampai jam… | An exception for today ending at the chosen time. The allowance is raised so the child can really use the PC until then: `max(today's minutes, used + minutes from now to the end − extra time already given)` |
| Besok libur | An exception for tomorrow with the child's Saturday schedule |
| Rentang libur sekolah | One exception per day from a start date to an end date (at most 92 days), same values, default the Saturday schedule. Existing exceptions in the range are replaced, after a confirmation |

- No schema change: a range is one `schedule_exceptions` row per date.

### 2. Turns

**Words.** *Holder*: the child using the console now. *Requester*: the child asking. A child **can use** the PC when today's window is open and minutes remain.

**Slot rule.** It is the **requester's slot** when the requester can use the PC and either the holder no longer can, or the requester's window started later than the holder's. Otherwise it is still the holder's slot. A child without a limit has a window starting 00:00. With identical windows the holder always gets to choose (decision 2).

**Asking.** The phone portal gets a "Minta giliran" tab with a "Saya:" choice, remembered on that phone. A request is refused when: nobody is using the PC (sign in directly), the holder is not a child, the requester is the holder, the requester cannot use the PC now, another request is open, or the parent declined this requester in the last 15 minutes. Turn requests work without internet and do not count against the daily request limit.

**States.**

| State | Meaning | Leaves to |
|---|---|---|
| `ASKING` | Holder's slot; popup with three choices, 5 minutes to answer | `COUNTDOWN` (5 or 15 min chosen), `ESCALATED` ("Nanti dulu" or no answer) |
| `ESCALATED` | Waiting for the parent | `COUNTDOWN` (parent approves), `DECLINED` |
| `COUNTDOWN` | The holder's PC locks at a set time. In the requester's slot it starts here, with wrap-up minutes and no way to refuse | `HANDOVER` |
| `HANDOVER` | The holder is locked and **held**: unlock and sign-in are refused | `DONE` |
| `DECLINED`, `CANCELLED`, `DONE` | Closed | — |

- "Nanti dulu" is therefore usable once per request: it moves the request out of the holder's hands. An answer after the 5 minutes is not accepted.
- Between parent decisions the first wins. Declining a running countdown is a separate, explicit act (cancel), so a late "Tolak" after someone else approved changes nothing.
- Closing the popup is not an answer; the 5-minute timer decides.
- `ASKING` / `ESCALATED`: if the requester or a third child gets the PC anyway, the request closes with no hold. If the holder only locks the screen, the timer keeps running.
- `COUNTDOWN`: if the holder stops using the PC early (locks, signs out, switches), the turn passes at once.
- **The hold ends** when the requester has not been using the PC for 10 minutes in a row (including never signing in), the requester can no longer use it, the parent releases it, or the day changes (decision 3).
- The requester or parent can cancel before the lock. Every request closes at midnight.
- While held, the holder can still ask for a turn back; the normal rules apply.

**Wrap-up minutes**: setting `turn_wrapup_minutes`, default 10, 1–60, in web Pengaturan. It is also what the parent's "Setujui" gives on an escalated request.

**Handover** uses the existing lock (`WTSDisconnectSession`). The holder's programs stay open and unused minutes are kept. A native warning appears 1 minute before, because it shows above full-screen games.

**Enforcement** lives in a new service worker on a 5-second tick (the usage monitor's 60 s is too coarse). State is in a new `turn_requests` table, so a service restart or sleep resumes where it was.

**What each person sees.**

| Who | Where | What |
|---|---|---|
| Holder | Agent popup | `ASKING`: "X minta giliran", the three choices, time left to answer. Forced: "Giliran X", countdown, one "Mengerti" button |
| Holder | Widget | The main countdown never exceeds the time to the lock; a line "Sekarang: … · Berikutnya: …" when there are two or more children |
| Requester | Portal | Their request's state, refreshed every 5 s, with "Batalkan" |
| Parent | Web Beranda | A "who now, who next" strip; a request card for escalated turns (Setujui / Tolak, reusing `request-card.js` and `decline-sheet.js`); cancel a countdown or release a hold |
| Parent | Telegram | Escalations, with approve and decline buttons; queued while offline and dropped if already decided |

"Next" is the open request's requester; otherwise the other child whose window starts soonest later today; otherwise nobody.

**Overlap highlight.** In the schedule editor each day shows "Bertabrakan dengan {child} 15:00–18:00" when the edited window overlaps another child's weekly window that day. It updates as the parent types.

**Ready for chat.** A turn request is one row with codes, ids and timestamps, never stored sentences. Parent decisions go through one endpoint shaped like `resolve-request`, and first writer wins. Project 5 only has to render the same card in the chat and add push.

**API.**

| Route | Who | Note |
|---|---|---|
| `GET /api/turn/state?user=`, `POST /api/turn`, `POST /api/turn/cancel` | Portal | No sign-in, like `/api/request` |
| `POST /api/agent/turn/respond` | Agent | Loopback only, so a phone cannot answer for the holder |
| `GET /api/agent/status` | Agent | Adds `turn` and `turnBoard` |
| `POST /api/admin/turn/resolve` | Web admin | `approve`, `decline`, `release`; 409 when already decided |
| `GET /api/admin/dashboard` | Web admin | Adds `turn` and `turns` |

### 3. Frequently used apps

- **No new table is needed.** `app_usage` already holds one row per child, date and process, and is kept 30 days (`DatabaseManager.RetentionDays`). The 50,000-row cap applies to the event log only.
- `GET /api/admin/apps?userId=` returns every app used in the last 30 days: process name, latest window title, minutes in 7 days, minutes in 30 days, last used date. Names are grouped without regard to case.
- Web Aktivitas gets a card "Aplikasi yang sering dipakai" with a 7 / 30 day switch that sets the order. Both totals and the last used date are shown.
- What the numbers mean: the foreground window sampled every 20 s. A game left open and idle counts; a program running in the background does not. History older than 30 days is not available.

### 4. Leftovers

- **Taken minutes.** Taking time returns the minutes actually removed. The web toast and the event show that number; when it is 0 the toast says there was nothing to take and no event is logged.
- **Error codes: yes, fix it in project 3, narrowly.** The turn screen adds several refusals a child must understand, and today an English portal shows only "could not send". Errors from `/api/request`, the turn routes and the new exception routes carry `code` (and `args`) beside the existing `error` text; the web shows `error.<code>` in the viewer's language. Telegram texts, stored event details and settings validation stay as they are.

## Decisions

Decided: the user confirmed all eight as recommended (2026-12-11).

| # | Question | Decided |
|---|---|---|
| 1 | Also offer "Minta giliran" on the holder's widget, for a child without a phone? | No. Phone only. A child without a phone asks in person or asks the parent |
| 2 | Windows overlap: whose slot is it? | The later-starting window; a tie goes to the holder |
| 3 | How long is the first child held after handover? | Until the other child is away 10 minutes, runs out, or the parent releases |
| 4 | "Hari ini sampai jam…": raise the allowance too? | Yes, otherwise the child can run out before that time |
| 5 | What does "Besok libur" give? | The child's Saturday schedule |
| 6 | May a child ask again right after a "no" from the parent? | Not for 15 minutes |
| 7 | School holiday range for all children at once? | No, per child as everything else on Jadwal |
| 8 | Include the `Win+L` lock-state fix? | Yes, turns depend on it. Done in plan Task 1; the real-PC check is in the plan checklist |

## Verification

- The self-check runner gets one file per task under `tests/ParentalControl.Tests/Phase3/`. Turn rules and transitions are tested without Windows sessions: the service passes in "which child is using the PC".
- `schedule-model.js` imports nothing, so its preset, overlap and grouping rules are tested with `node`.
- Build, self-check, UI smoke and JS syntax gates as in project 2.
- Manual checks on a real PC with two child accounts and a phone (end of the plan). Locking, fast user switching and the popup over a full-screen game cannot be proved headless.
