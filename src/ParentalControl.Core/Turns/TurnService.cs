using ParentalControl.Core.Links;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;

namespace ParentalControl.Core.Turns;

public enum TurnEffectKind { Escalated, WarnHolder, LockHolder }

/// <summary>Something the service has to do; the row already says it happened.</summary>
public sealed record TurnEffect(TurnEffectKind Kind, TurnRequest Request);

public sealed record TurnCreateResult(TurnRequest? Request, string? ErrorCode);

public sealed record TurnBoard(int? NowUserId, int? NextUserId, TimeOnly? NextAt);

/// <summary>
/// Turn transitions. "activeUserId" is the account using the console unlocked, or null; the caller supplies
/// it, so nothing here asks Windows. A request lives for one day only.
/// </summary>
public static class TurnService
{
    private static readonly TimeSpan AnswerWindow = TimeSpan.FromMinutes(5);
    private static readonly TimeSpan HoldIdleLimit = TimeSpan.FromMinutes(10);
    private static readonly TimeSpan DeclineCooldown = TimeSpan.FromMinutes(15);
    private static readonly TimeSpan WarnBefore = TimeSpan.FromSeconds(60);

    private static readonly object CreateLock = new();
    private static DateOnly _cleanedOn;

    public static TurnCreateResult Create(int requesterId, int? activeUserId, DateTime now)
    {
        static TurnCreateResult Refuse(string code) => new(null, code);

        if (!IsChild(requesterId)) return Refuse(ErrorCodes.TurnUnknownChild);
        if (activeUserId is not { } holderId) return Refuse(ErrorCodes.TurnNoHolder);
        if (!IsChild(holderId)) return Refuse(ErrorCodes.TurnHolderNotChild);
        if (holderId == requesterId) return Refuse(ErrorCodes.TurnSameChild);

        var requester = TurnRules.SlotNow(requesterId, now);
        if (!requester.CanUse) return Refuse(ErrorCodes.TurnNotYourTime);

        // Two phones asking at once must not both pass the "one open request" check.
        lock (CreateLock)
        {
            if (OpenRequest(now) != null) return Refuse(ErrorCodes.TurnAlreadyOpen);
            if (TurnRequestRepository.LastDeclined(requesterId)?.ResolvedAt is { } declined && now - declined < DeclineCooldown)
                return Refuse(ErrorCodes.TurnCooldown);

            var request = new TurnRequest
            {
                RequesterId = requesterId,
                HolderId = holderId,
                Status = TurnStatus.ASKING,
                CreatedAt = now,
                AnswerBy = now + AnswerWindow
            };
            if (TurnRules.IsRequesterSlot(requester, TurnRules.SlotNow(holderId, now)))
            {
                request.Status = TurnStatus.COUNTDOWN;
                request.DecidedBy = "schedule";
                request.LockAt = now.AddMinutes(SettingsRepository.GetTurnWrapUpMinutes());
            }
            return new TurnCreateResult(TurnRequestRepository.Add(request), null);
        }
    }

    /// <summary>The holder's answer, "5", "15" or "later", while the answer window is open.</summary>
    public static bool Answer(int id, int holderId, string answer, DateTime now) => Change(id, now, row =>
    {
        if (row.Status != TurnStatus.ASKING || row.HolderId != holderId || now >= row.AnswerBy) return false;
        switch (answer)
        {
            case "5" or "15":
                row.Status = TurnStatus.COUNTDOWN;
                row.DecidedBy = "holder";
                row.LockAt = now.AddMinutes(answer == "5" ? 5 : 15);
                return true;
            case "later":
                row.Status = TurnStatus.ESCALATED;
                row.EscalationReason = "refused";
                return true;
            default:
                return false;
        }
    });

    /// <summary>
    /// The parent's decision: "approve" (0-60 minutes, default the wrap-up setting), "decline" or "release".
    /// A running countdown is declined only with <paramref name="cancelCountdown"/>, so a decline button that
    /// is answered after someone else approved changes nothing.
    /// </summary>
    public static bool Decide(int id, string action, int? minutes, string? reason, DateTime now, bool cancelCountdown = false) => Change(id, now, row =>
    {
        var pending = row.Status is TurnStatus.ASKING or TurnStatus.ESCALATED;
        switch (action)
        {
            case "approve" when pending && minutes is null or >= 0 and <= 60:
                row.Status = TurnStatus.COUNTDOWN;
                row.DecidedBy = "admin";
                row.LockAt = now.AddMinutes(minutes ?? SettingsRepository.GetTurnWrapUpMinutes());
                return true;
            case "decline" when pending || (cancelCountdown && row.Status == TurnStatus.COUNTDOWN):
                row.Status = TurnStatus.DECLINED;
                row.DecidedBy = "admin";
                row.DeclineReason = reason;
                row.ResolvedAt = now;
                return true;
            case "release" when row.Status == TurnStatus.HANDOVER:
                Close(row, TurnStatus.DONE, now);
                return true;
            default:
                return false;
        }
    });

    /// <summary>The requester gives up, any time before the lock.</summary>
    public static bool Cancel(int id, int requesterId, DateTime now) => Change(id, now, row =>
    {
        if (row.RequesterId != requesterId || !IsOpen(row.Status)) return false;
        Close(row, TurnStatus.CANCELLED, now);
        return true;
    });

    /// <summary>Moves every live request forward. At most one effect per request.</summary>
    public static IReadOnlyList<TurnEffect> Tick(int? activeUserId, DateTime now)
    {
        var today = DateOnly.FromDateTime(now);
        if (_cleanedOn != today)
        {
            TurnRequestRepository.DeleteOlderThan(today.AddDays(-DatabaseManager.RetentionDays));
            _cleanedOn = today;
        }

        var effects = new List<TurnEffect>();
        foreach (var row in TurnRequestRepository.GetLive())
        {
            var was = row.Status;
            var effect = Advance(row, activeUserId, now);
            // Written even when nothing changed: a row closed meanwhile must not produce an effect.
            if (!TurnRequestRepository.TryUpdate(row, was)) continue;
            if (row.Status == TurnStatus.HANDOVER && was != TurnStatus.HANDOVER) CloseOtherHolds(row.Id, now);
            if (effect is { } kind) effects.Add(new TurnEffect(kind, row));
        }
        return effects;
    }

    /// <summary>The requester's id while <paramref name="userId"/> is held, else null.</summary>
    public static int? HeldBy(int userId, DateTime now)
    {
        // Checks the end conditions itself: an unlock can come before the first tick after sleep.
        var hold = TurnRequestRepository.GetLive().FirstOrDefault(r =>
            r.Status == TurnStatus.HANDOVER && r.HolderId == userId && r.CreatedAt.Date == now.Date);
        if (hold == null || IdleTooLong(hold, now) || !TurnRules.SlotNow(hold.RequesterId, now).CanUse) return null;
        return hold.RequesterId;
    }

    /// <summary>Who is using the PC and who is next.</summary>
    public static TurnBoard Board(int? activeUserId, DateTime now)
    {
        int? current = activeUserId is { } id && IsChild(id) ? id : null;

        if (OpenRequest(now) is { } open)
            return new TurnBoard(current, open.RequesterId, open.LockAt is { } at ? TimeOnly.FromDateTime(at) : null);

        var date = DateOnly.FromDateTime(now);
        var time = TimeOnly.FromDateTime(now);
        int? next = null;
        TimeOnly? nextAt = null;
        foreach (var child in UserRepository.GetAll().Where(u => u.IsRestricted && u.Id != current))
        {
            var limit = ScheduleRepository.GetEffectiveLimit(child.Id, date.DayOfWeek, date);
            if (limit == null || limit.ScheduleStart <= time) continue;
            if (ChildAllowance.Compute(child, limit, UsageRepository.GetUsage(child.Id, date)).Status.RemainingMinutes == 0) continue;
            if (nextAt == null || limit.ScheduleStart < nextAt) (next, nextAt) = (child.Id, limit.ScheduleStart);
        }
        return new TurnBoard(current, next, nextAt);
    }

    private static TurnEffectKind? Advance(TurnRequest row, int? activeUserId, DateTime now)
    {
        if (row.CreatedAt.Date != now.Date)
        {
            Close(row, TurnStatus.DONE, now);
            return null;
        }

        var requesterCanUse = TurnRules.SlotNow(row.RequesterId, now).CanUse;
        switch (row.Status)
        {
            case TurnStatus.ASKING or TurnStatus.ESCALATED:
                if (!requesterCanUse) Close(row, TurnStatus.CANCELLED, now);
                else if (activeUserId != null && activeUserId != row.HolderId) Close(row, TurnStatus.DONE, now);
                else if (row.Status == TurnStatus.ASKING && now >= row.AnswerBy)
                {
                    row.Status = TurnStatus.ESCALATED;
                    row.EscalationReason = "no_answer";
                }
                else if (row.Status == TurnStatus.ESCALATED && !row.Notified)
                {
                    row.Notified = true;
                    return TurnEffectKind.Escalated;
                }
                return null;

            case TurnStatus.COUNTDOWN:
                if (!requesterCanUse) Close(row, TurnStatus.CANCELLED, now);
                else if (activeUserId != row.HolderId) row.Status = TurnStatus.HANDOVER;
                else if (now >= row.LockAt)
                {
                    row.Status = TurnStatus.HANDOVER;
                    return TurnEffectKind.LockHolder;
                }
                else if (!row.Warned && row.LockAt - now <= WarnBefore)
                {
                    row.Warned = true;
                    return TurnEffectKind.WarnHolder;
                }
                return null;

            case TurnStatus.HANDOVER:
                if (!requesterCanUse)
                {
                    Close(row, TurnStatus.DONE, now);
                    return null;
                }
                if (activeUserId == row.RequesterId) row.IdleSince = null;
                else
                {
                    row.IdleSince ??= now;
                    if (IdleTooLong(row, now))
                    {
                        Close(row, TurnStatus.DONE, now);
                        return null;
                    }
                }
                return activeUserId == row.HolderId ? TurnEffectKind.LockHolder : null;

            default:
                return null;
        }
    }

    private static void CloseOtherHolds(int keepId, DateTime now)
    {
        foreach (var other in TurnRequestRepository.GetLive().Where(r => r.Id != keepId && r.Status == TurnStatus.HANDOVER))
        {
            Close(other, TurnStatus.DONE, now);
            TurnRequestRepository.TryUpdate(other, TurnStatus.HANDOVER);
        }
    }

    /// <summary>Applies a change to today's row. Retried once, for a tick that moved the row in between.</summary>
    /// <summary>Raised with the stored row after every answer, decision or cancel (any channel). Tick effects are not included.</summary>
    public static event Action<TurnRequest>? Changed;

    private static bool Change(int id, DateTime now, Func<TurnRequest, bool> apply)
    {
        for (var attempt = 0; attempt < 2; attempt++)
        {
            var row = TurnRequestRepository.GetById(id);
            if (row == null || row.CreatedAt.Date != now.Date) return false;
            var was = row.Status;
            if (!apply(row)) return false;
            if (TurnRequestRepository.TryUpdate(row, was))
            {
                try { Changed?.Invoke(row); }
                catch { /* a mirror must never undo a decision */ }
                return true;
            }
        }
        return false;
    }

    private static void Close(TurnRequest row, TurnStatus status, DateTime now)
    {
        row.Status = status;
        row.ResolvedAt = now;
    }

    /// <summary>Today's request that still waits for its lock, if any.</summary>
    private static TurnRequest? OpenRequest(DateTime now) =>
        TurnRequestRepository.GetLive().FirstOrDefault(r => IsOpen(r.Status) && r.CreatedAt.Date == now.Date);

    private static bool IsOpen(TurnStatus status) =>
        status is TurnStatus.ASKING or TurnStatus.ESCALATED or TurnStatus.COUNTDOWN;

    private static bool IdleTooLong(TurnRequest row, DateTime now) => now - row.IdleSince >= HoldIdleLimit;

    private static bool IsChild(int userId) => UserRepository.GetById(userId)?.IsRestricted == true;
}
