using ParentalControl.Core.Data;
using ParentalControl.Core.Models;

namespace ParentalControl.Core.Services;

public enum RequestOutcome { NotFound, Invalid, AlreadyResolved, Approved, ScheduleApproved, Declined }

/// <param name="Minutes">What was granted: the extension minutes, or the minutes of the schedule day that was saved.</param>
/// <param name="Partial">Approved, but with less than asked (fewer minutes, or another window for a schedule change).</param>
public sealed record RequestDecisionResult(RequestOutcome Outcome, GraceRequest? Request, string UntilText = "",
    int Minutes = 0, bool Partial = false);

/// <summary>A parent's own numbers for a <c>schedule_change</c>; a null field keeps what the child asked for.</summary>
public sealed record ScheduleOverride(int? Minutes, TimeOnly? Start, TimeOnly? End);

/// <summary>Approves or declines a pending request exactly once. Logging and popups are the caller's job.</summary>
public static class RequestDecision
{
    private const int MaxReasonLength = 200;

    /// <summary>Raised after every decision this call made (not for a lost race), whatever channel it came from.</summary>
    public static event Action<RequestDecisionResult>? Decided;

    public static RequestDecisionResult Apply(int requestId, bool approve, int minutes, string? reason, DateTime now,
        bool permanentSchedule = false, ScheduleOverride? scheduleOverride = null)
    {
        var result = Decide(requestId, approve, minutes, reason, now, permanentSchedule, scheduleOverride);
        if (result.Outcome is RequestOutcome.Approved or RequestOutcome.ScheduleApproved or RequestOutcome.Declined)
        {
            try { Decided?.Invoke(result); }
            catch { /* a mirror must never undo a decision */ }
        }
        return result;
    }

    private static RequestDecisionResult Decide(int requestId, bool approve, int minutes, string? reason, DateTime now,
        bool permanentSchedule, ScheduleOverride? over)
    {
        var req = GraceRequestRepository.GetById(requestId);
        if (req == null) return new(RequestOutcome.NotFound, null);

        var isSchedule = req.RequestType == "schedule_change";
        if (approve && !isSchedule && minutes is < 1 or > 1440) return new(RequestOutcome.Invalid, req);
        if (!isSchedule) over = null;
        if (over?.Minutes is < 1 or > 480) return new(RequestOutcome.Invalid, req);

        var declineReason = approve || string.IsNullOrWhiteSpace(reason) ? null : reason.Trim();
        if (declineReason?.Length > MaxReasonLength) declineReason = declineReason[..MaxReasonLength];

        // Claim the request first: whoever loses this (Telegram, a second tap) grants nothing.
        if (!GraceRequestRepository.TryResolve(requestId, approve ? "APPROVED" : "DECLINED", declineReason))
            return new(RequestOutcome.AlreadyResolved, GraceRequestRepository.GetById(requestId));

        req = GraceRequestRepository.GetById(requestId)!;
        if (!approve) return new(RequestOutcome.Declined, req);

        // The parent's numbers win over the child's; with no override this is exactly the child's ask.
        var dayMinutes = over?.Minutes ?? (req.RequestedMinutes > 0 ? req.RequestedMinutes : 120);
        var dayStart = over?.Start ?? req.RequestedStart ?? new TimeOnly(8, 0);
        var dayEnd = over?.End ?? req.RequestedEnd ?? new TimeOnly(21, 0);
        var partial = over != null
            && (dayMinutes != req.RequestedMinutes
                || (req.RequestedStart != null && dayStart != req.RequestedStart)
                || (req.RequestedEnd != null && dayEnd != req.RequestedEnd));

        if (isSchedule && permanentSchedule)
        {
            ScheduleRepository.SaveDaySchedule(new DaySchedule
            {
                UserId = req.UserId,
                DayOfWeek = (req.TargetDate ?? req.Date).DayOfWeek,
                DailyMinutes = dayMinutes,
                ScheduleStart = dayStart,
                ScheduleEnd = dayEnd
            });
            return new(RequestOutcome.ScheduleApproved, req, Minutes: dayMinutes, Partial: partial);
        }

        if (isSchedule)
        {
            // Same defaults as the approval messages in TelegramBotService.
            ScheduleExceptionRepository.Upsert(new ScheduleException
            {
                UserId = req.UserId,
                ExceptionDate = req.TargetDate ?? req.Date,
                DailyMinutes = dayMinutes,
                ScheduleStart = dayStart,
                ScheduleEnd = dayEnd,
                CreatedAt = now
            });
            return new(RequestOutcome.ScheduleApproved, req, Minutes: dayMinutes, Partial: partial);
        }

        // Only a grant for today can move today's window; a future-dated one just adds minutes.
        var until = "";
        if (req.Date == DateOnly.FromDateTime(now))
            until = BonusGrant.Grant(req.UserId, minutes, now).UntilText;
        else
            UsageRepository.AddBonusMinutes(req.UserId, req.Date, minutes);

        return new(RequestOutcome.Approved, req, until, minutes, minutes < req.RequestedMinutes);
    }
}
