using System.Diagnostics;
using System.Globalization;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Turns;

namespace ParentalControl.Tests.Phase3;

/// <summary>Turn rules and transitions, with "who is using the PC" passed in.</summary>
internal static class TurnChecks
{
    private static readonly List<User> Kids = [];

    public static void Run()
    {
        var t = DateTime.Today.AddHours(15).AddMinutes(30);
        Fresh();

        Slot S(bool use, int h) => new(use, new TimeOnly(h, 0));
        Debug.Assert(TurnRules.IsRequesterSlot(S(true, 15), S(true, 13)), "Later start owns the slot");
        Debug.Assert(!TurnRules.IsRequesterSlot(S(true, 8), S(true, 8)), "Identical windows: holder chooses");
        Debug.Assert(!TurnRules.IsRequesterSlot(S(true, 8), S(true, 15)), "Holder started later");
        Debug.Assert(TurnRules.IsRequesterSlot(S(true, 8), S(false, 15)), "Holder out of time");
        Debug.Assert(!TurnRules.IsRequesterSlot(S(false, 15), S(true, 8)), "Requester cannot use");
        Debug.Assert(TurnRules.SlotFor(null, null, new TimeOnly(15, 30)) == S(true, 0), "No limit");
        var window = new LimitConfig { DailyMinutes = 60, ScheduleStart = new TimeOnly(13, 0), ScheduleEnd = new TimeOnly(18, 0) };
        Debug.Assert(TurnRules.SlotFor(window, null, new TimeOnly(13, 0)) == S(true, 13), "Window opens at its start");
        Debug.Assert(!TurnRules.SlotFor(window, null, new TimeOnly(12, 59)).CanUse && !TurnRules.SlotFor(window, null, new TimeOnly(18, 0)).CanUse, "Outside the window");
        Debug.Assert(!TurnRules.SlotFor(window, new UsageRecord { MinutesUsed = 60 }, new TimeOnly(15, 0)).CanUse, "No minutes left");

        var a = Kid("TurnA", "08:00", "22:00"); var b = Kid("TurnB", "08:00", "22:00");
        var parent = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7199", "TurnParent", false);
        Kids.Add(parent);

        // refusals
        Debug.Assert(TurnService.Create(parent.Id, a.Id, t).ErrorCode == ErrorCodes.TurnUnknownChild, "Not a child");
        Debug.Assert(TurnService.Create(b.Id, null, t).ErrorCode == ErrorCodes.TurnNoHolder, "PC free");
        Debug.Assert(TurnService.Create(b.Id, parent.Id, t).ErrorCode == ErrorCodes.TurnHolderNotChild, "Parent has it");
        Debug.Assert(TurnService.Create(a.Id, a.Id, t).ErrorCode == ErrorCodes.TurnSameChild, "Own turn");
        Debug.Assert(TurnService.Create(b.Id, a.Id, DateTime.Today.AddHours(23)).ErrorCode == ErrorCodes.TurnNotYourTime, "Window closed");

        // holder chooses; once only
        var r = TurnService.Create(b.Id, a.Id, t).Request!;
        Debug.Assert(r.Status == TurnStatus.ASKING && r.AnswerBy == t.AddMinutes(5), "Asking");
        Debug.Assert(TurnService.Create(b.Id, a.Id, t).ErrorCode == ErrorCodes.TurnAlreadyOpen, "One at a time");
        Debug.Assert(!TurnService.Answer(r.Id, b.Id, "5", t), "Only the holder answers");
        Debug.Assert(!TurnService.Answer(r.Id, a.Id, "60", t), "Only the three choices");
        Debug.Assert(TurnService.Answer(r.Id, a.Id, "later", t.AddMinutes(1)), "Refused once");
        Debug.Assert(!TurnService.Answer(r.Id, a.Id, "5", t.AddMinutes(1)), "No second answer");
        Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(1)).Single().Kind == TurnEffectKind.Escalated, "Parent told");
        Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(2)).Count == 0, "Told once");
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.EscalationReason == "refused", "Refusal recorded");
        Debug.Assert(TurnService.Decide(r.Id, "decline", null, "x", t.AddMinutes(3)), "Parent declines");
        Debug.Assert(!TurnService.Decide(r.Id, "approve", 10, null, t.AddMinutes(3)), "First decision wins");
        var declined = TurnRequestRepository.GetById(r.Id)!;
        Debug.Assert(declined is { Status: TurnStatus.DECLINED, DecidedBy: "admin", DeclineReason: "x" } && declined.ResolvedAt == t.AddMinutes(3), "Decline stored");
        Debug.Assert(TurnService.Create(b.Id, a.Id, t.AddMinutes(10)).ErrorCode == ErrorCodes.TurnCooldown, "15 minute cooldown");
        Debug.Assert(TurnService.Create(b.Id, a.Id, t.AddMinutes(18)).Request != null, "Cooldown over");

        // no answer escalates, and a late answer does not undo it
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
        Debug.Assert(!TurnService.Answer(r.Id, a.Id, "5", t.AddMinutes(5)), "Too late to answer");
        TurnService.Tick(a.Id, t.AddMinutes(5));
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.EscalationReason == "no_answer", "Timeout");

        // two parent decisions: the first wins, a countdown is cancelled only on purpose
        Debug.Assert(!TurnService.Decide(r.Id, "approve", 61, null, t.AddMinutes(6)), "Minutes 0-60");
        Debug.Assert(TurnService.Decide(r.Id, "approve", null, null, t.AddMinutes(6)), "Approve");
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.LockAt == t.AddMinutes(16), "Wrap-up minutes by default");
        Debug.Assert(!TurnService.Decide(r.Id, "decline", null, null, t.AddMinutes(6)), "A late decline changes nothing");
        Debug.Assert(!TurnService.Decide(r.Id, "release", null, null, t.AddMinutes(6)), "Nothing to release yet");
        Debug.Assert(TurnService.Decide(r.Id, "decline", null, null, t.AddMinutes(7), cancelCountdown: true), "Parent cancels the countdown");

        // a stale write loses
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
        var stale = TurnRequestRepository.GetById(r.Id)!;
        Debug.Assert(TurnService.Cancel(r.Id, b.Id, t), "Requester cancels");
        stale.Status = TurnStatus.COUNTDOWN;
        Debug.Assert(!TurnRequestRepository.TryUpdate(stale, TurnStatus.ASKING), "Status moved on");
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.CANCELLED, "Unchanged");

        // only the requester cancels, and only before the lock
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
        Debug.Assert(!TurnService.Cancel(r.Id, a.Id, t), "Holder cannot cancel");
        TurnService.Answer(r.Id, a.Id, "5", t);
        TurnService.Tick(a.Id, t.AddMinutes(5));
        Debug.Assert(!TurnService.Cancel(r.Id, b.Id, t.AddMinutes(5)), "Locked already");
        Debug.Assert(TurnService.Decide(r.Id, "release", null, null, t.AddMinutes(6)), "Parent releases");
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(6)) == null, "Released");

        // accept, warn, lock, hold
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
        TurnService.Answer(r.Id, a.Id, "5", t);
        Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(4).AddSeconds(5)).Single().Kind == TurnEffectKind.WarnHolder, "Warn");
        Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(4).AddSeconds(10)).Count == 0, "Warn once");
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(4)) == null, "Not held before the lock");
        Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(5)).Single().Kind == TurnEffectKind.LockHolder, "Lock");
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(5)) == b.Id, "Held");
        Debug.Assert(TurnService.HeldBy(b.Id, t.AddMinutes(5)) == null, "The requester is not held");
        Debug.Assert(TurnService.Tick(a.Id, t.AddMinutes(6)).Single().Kind == TurnEffectKind.LockHolder, "Switching back locks again");
        TurnService.Tick(b.Id, t.AddMinutes(7));
        TurnService.Tick(null, t.AddMinutes(30)); TurnService.Tick(null, t.AddMinutes(39));
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(39)) == b.Id, "9 minutes away keeps the hold");
        TurnService.Tick(null, t.AddMinutes(40));
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(40)) == null, "10 minutes away ends it");

        // the hold also ends when the requester runs out, even before the next tick
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!; TurnService.Answer(r.Id, a.Id, "5", t);
        TurnService.Tick(a.Id, t.AddMinutes(5));
        UsageRepository.SetUsage(b.Id, DateOnly.FromDateTime(t), 600);
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(6)) == null, "Requester out of time");
        TurnService.Tick(b.Id, t.AddMinutes(6));
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.DONE, "Hold closed");
        UsageRepository.SetUsage(b.Id, DateOnly.FromDateTime(t), 0);

        // the held child asks for the turn back; its handover closes the old hold
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!; TurnService.Answer(r.Id, a.Id, "5", t);
        TurnService.Tick(a.Id, t.AddMinutes(5));
        var back = TurnService.Create(a.Id, b.Id, t.AddMinutes(6)).Request!;
        TurnService.Answer(back.Id, b.Id, "5", t.AddMinutes(6));
        var effects = TurnService.Tick(b.Id, t.AddMinutes(11));
        Debug.Assert(effects.Single() is { Kind: TurnEffectKind.LockHolder } e && e.Request.Id == back.Id, "Only the new holder is locked");
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.DONE, "Old hold closed");
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddMinutes(11)) == null && TurnService.HeldBy(b.Id, t.AddMinutes(11)) == a.Id, "Hold swapped");

        // someone else takes the PC while the request is unanswered: closed, nobody held
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
        TurnService.Tick(b.Id, t.AddMinutes(1));
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.DONE && TurnService.HeldBy(a.Id, t.AddMinutes(1)) == null, "No hold");

        // holder walks away
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
        TurnService.Tick(null, t.AddMinutes(1));
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.ASKING, "Locking the screen does not dodge the timer");
        TurnService.Answer(r.Id, a.Id, "15", t.AddMinutes(1));
        TurnService.Tick(null, t.AddMinutes(2));
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.HANDOVER, "Leaving early passes the turn");

        // restart or sleep past the deadline, and the next day
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!; TurnService.Answer(r.Id, a.Id, "5", t);
        Debug.Assert(TurnService.Tick(a.Id, t.AddHours(2)).Any(x => x.Kind == TurnEffectKind.LockHolder), "Passed deadline locks at once");
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddDays(1)) == null, "Yesterday's hold is void before any tick");
        TurnService.Tick(a.Id, t.AddDays(1));
        Debug.Assert(TurnService.HeldBy(a.Id, t.AddDays(1)) == null, "Nothing carries over");
        Debug.Assert(TurnRequestRepository.GetById(r.Id)!.Status == TurnStatus.DONE, "Yesterday's row closed");

        // rows older than 30 days are removed
        Fresh(); r = TurnService.Create(b.Id, a.Id, t).Request!;
        Debug.Assert(TurnRequestRepository.DeleteOlderThan(DateOnly.FromDateTime(t)) == 0, "Today's row stays");
        Debug.Assert(TurnRequestRepository.DeleteOlderThan(DateOnly.FromDateTime(t).AddDays(1)) == 1 && TurnRequestRepository.GetById(r.Id) == null, "Old row removed");

        // requester's slot: forced
        Fresh();
        var early = Kid("TurnEarly", "13:00", "18:00"); var late = Kid("TurnLate", "15:00", "20:00");
        var board = TurnService.Board(early.Id, DateTime.Today.AddHours(14));
        Debug.Assert(board == new TurnBoard(early.Id, late.Id, new TimeOnly(15, 0)), $"Next by window: {board}");
        r = TurnService.Create(late.Id, early.Id, t).Request!;
        Debug.Assert(r.Status == TurnStatus.COUNTDOWN && r.DecidedBy == "schedule" && r.LockAt == t.AddMinutes(10), "Wrap-up only");
        Debug.Assert(!TurnService.Answer(r.Id, early.Id, "later", t), "No refusing");
        board = TurnService.Board(early.Id, t);
        Debug.Assert(board.NowUserId == early.Id && board.NextUserId == late.Id && board.NextAt == TimeOnly.FromDateTime(t.AddMinutes(10)), "Board");
        Debug.Assert(TurnService.Board(parent.Id, t).NowUserId == null, "A parent is not on the board");

        // one child without a limit: the holder chooses
        Fresh();
        var free = Kid("TurnFree", "00:00", "23:59");
        LimitRepository.Delete(free.Id);
        Debug.Assert(TurnService.Create(free.Id, a.Id, t).Request!.Status == TurnStatus.ASKING, "No limit never forces");

        Debug.Assert(SettingsRepository.GetTurnWrapUpMinutes() == 10, "Default wrap-up");
        foreach (var (json, ok) in new[] { ("""{"turnWrapUpMinutes":1}""", true), ("""{"turnWrapUpMinutes":0}""", false), ("""{"turnWrapUpMinutes":61}""", false), ("""{"turnWrapUpMinutes":"5"}""", false) })
            Debug.Assert(SettingsInput.TryApply(JsonDocument.Parse(json).RootElement, out _) == ok, json);
        Debug.Assert(SettingsRepository.GetTurnWrapUpMinutes() == 1, "Saved wrap-up");
        SettingsRepository.Set(SettingsRepository.KeyTurnWrapUpMinutes, "500");
        Debug.Assert(SettingsRepository.GetTurnWrapUpMinutes() == 60, "Clamped");
        SettingsRepository.Set(SettingsRepository.KeyTurnWrapUpMinutes, "10");

        Fresh();
        foreach (var kid in Kids) UserRepository.DeleteBySid(kid.Sid);
        Console.WriteLine("✅ Turn Rules Passed.");
    }

    private static User Kid(string name, string start, string end, int minutes = 600)
    {
        var kid = UserRepository.Upsert($"S-1-5-21-999999999-999999999-999999999-{7100 + Kids.Count}", name, true);
        LimitRepository.Upsert(new LimitConfig
        {
            UserId = kid.Id,
            DailyMinutes = minutes,
            ScheduleStart = TimeOnly.ParseExact(start, "HH:mm", CultureInfo.InvariantCulture),
            ScheduleEnd = TimeOnly.ParseExact(end, "HH:mm", CultureInfo.InvariantCulture)
        });
        Kids.Add(kid);
        return kid;
    }

    private static void Fresh() => TurnRequestRepository.DeleteOlderThan(DateOnly.MaxValue);
}
