using ParentalControl.Core.Data;
using ParentalControl.Core.Models;

namespace ParentalControl.Core.Services;

public enum RequestOutcome { NotFound, Invalid, AlreadyResolved, Approved, ScheduleApproved, Declined }

public sealed record RequestDecisionResult(RequestOutcome Outcome, GraceRequest? Request, string UntilText = "");

/// <summary>Approves or declines a pending request exactly once. Logging and popups are the caller's job.</summary>
public static class RequestDecision
{
    private const int MaxReasonLength = 200;

    public static RequestDecisionResult Apply(int requestId, bool approve, int minutes, string? reason, DateTime now, bool permanentSchedule = false)
    {
        var req = GraceRequestRepository.GetById(requestId);
        if (req == null) return new(RequestOutcome.NotFound, null);

        var isSchedule = req.RequestType == "schedule_change";
        if (approve && !isSchedule && minutes is < 1 or > 1440) return new(RequestOutcome.Invalid, req);

        var declineReason = approve || string.IsNullOrWhiteSpace(reason) ? null : reason.Trim();
        if (declineReason?.Length > MaxReasonLength) declineReason = declineReason[..MaxReasonLength];

        // Claim the request first: whoever loses this (Telegram, a second tap) grants nothing.
        if (!GraceRequestRepository.TryResolve(requestId, approve ? "APPROVED" : "DECLINED", declineReason))
            return new(RequestOutcome.AlreadyResolved, GraceRequestRepository.GetById(requestId));

        req = GraceRequestRepository.GetById(requestId)!;
        if (!approve) return new(RequestOutcome.Declined, req);

        if (isSchedule && permanentSchedule)
        {
            ScheduleRepository.SaveDaySchedule(new DaySchedule
            {
                UserId = req.UserId,
                DayOfWeek = (req.TargetDate ?? req.Date).DayOfWeek,
                DailyMinutes = req.RequestedMinutes > 0 ? req.RequestedMinutes : 120,
                ScheduleStart = req.RequestedStart ?? new TimeOnly(8, 0),
                ScheduleEnd = req.RequestedEnd ?? new TimeOnly(21, 0)
            });
            return new(RequestOutcome.ScheduleApproved, req);
        }

        if (isSchedule)
        {
            // Same defaults as the approval messages in TelegramBotService.
            ScheduleExceptionRepository.Upsert(new ScheduleException
            {
                UserId = req.UserId,
                ExceptionDate = req.TargetDate ?? req.Date,
                DailyMinutes = req.RequestedMinutes > 0 ? req.RequestedMinutes : 120,
                ScheduleStart = req.RequestedStart ?? new TimeOnly(8, 0),
                ScheduleEnd = req.RequestedEnd ?? new TimeOnly(21, 0),
                CreatedAt = now
            });
            return new(RequestOutcome.ScheduleApproved, req);
        }

        // Only a grant for today can move today's window; a future-dated one just adds minutes.
        var until = "";
        if (req.Date == DateOnly.FromDateTime(now))
            until = BonusGrant.Grant(req.UserId, minutes, now).UntilText;
        else
            UsageRepository.AddBonusMinutes(req.UserId, req.Date, minutes);

        return new(RequestOutcome.Approved, req, until);
    }
}
