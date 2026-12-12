using ParentalControl.Core.Links;
using System.Net;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Core.Services;
using ParentalControl.Service.Tunnel;

namespace ParentalControl.Service.Web;

public sealed record ScheduleDayView(
    DayOfWeek Day,
    string DayCode,
    string DayName,
    int Minutes,
    string TimeWindow,
    bool IsCustom,
    bool IsToday,
    bool HasException = false,
    string? ExceptionNote = null
);

/// <summary>Everything the child portal shows, served by GET /api/request/state.</summary>
public sealed record RequestStateDto(
    string Username,
    int RemainingMinutes,
    int RemainingSeconds,
    string Curfew,
    bool IsOffline,
    int RequestsSubmittedToday,
    int MaxDailyRequests,
    bool HasPendingRequest,
    string? LatestStatus,
    string? LatestDeclineReason,
    DateTime? LatestResolvedAt,
    IReadOnlyList<ScheduleDayView> Days,
    string LanguagePreset,
    bool IsAdminTesting,
    IReadOnlyList<string> AvailableUsers,
    bool IsSessionActive,
    bool IsSessionLocked,
    string DefaultScheduleSummary,
    string Today,
    // Through the VPS with a linked phone: one child, no picker. pcOffline is always false here: when the PC is off the VPS answers itself.
    bool ViaVps = false,
    bool PcOffline = false,
    string? ChatUrl = null,
    // What the child sees in place of "parent": the admin's own name.
    string AdminName = "admin"
);

public static class RequestState
{
    /// <summary>Tests replace this; default is the Windows TCP owner lookup for loopback callers.</summary>
    public static Func<HttpContext, string?> ResolveCallerSid = ctx =>
    {
        if (ctx.Connection.RemoteIpAddress is not { } ip || !IPAddress.IsLoopback(ip)) return null;
        return TcpOwner.GetSessionAndSid(new IPEndPoint(ip, ctx.Connection.RemotePort)) is { } owner ? owner.sid : null;
    };

    /// <summary>Picks whose portal to show; see <see cref="PortalUser.Resolve"/>.</summary>
    public static (User? User, bool IsAdminTesting) ResolveRequestUser(HttpContext ctx, SessionTracker sessionTracker, bool isAdminSession = false)
    {
        // Through the VPS the PC's console and the "?user=" are not evidence of anything: identity decides.
        if (ctx.TunnelIdentity() is { } tunnelled)
        {
            switch (tunnelled.Role)
            {
                case "child":
                    return (TunnelGate.LinkedChild(tunnelled), false);
                case "admin":
                    var testing = PortalUser.Resolve(null, ctx.Request.Query["user"].ToString(), true,
                        UserRepository.GetAll().Where(u => u.IsRestricted).ToList());
                    return (testing.User, testing.User != null);
                default:
                    return (null, false);
            }
        }

        var callerSid = ResolveCallerSid(ctx);
        return PortalUser.Resolve(callerSid, ctx.Request.Query["user"].ToString(), isAdminSession,
            UserRepository.GetAll().Where(u => u.IsRestricted).ToList());
    }

    public static async Task<RequestStateDto> BuildAsync(User targetUser, bool isAdminTesting, SessionTracker sessionTracker, bool viaVps = false)
    {
        var today = DateOnly.FromDateTime(DateTime.Now);
        var dayOfWeek = DateTime.Now.DayOfWeek;

        var limit = ScheduleRepository.GetEffectiveLimit(targetUser.Id, dayOfWeek, today);
        var usage = UsageRepository.GetUsage(targetUser.Id, today);
        var totalAllowed = ChildAllowance.Total(targetUser, limit?.DailyMinutes ?? 120, usage).Total;
        var used = usage?.MinutesUsed ?? 0;
        var dailyRemaining = Math.Max(0, totalAllowed - used);

        var sessions = sessionTracker.ActiveSessions.Values.ToList();
        var activeTargetSession = sessions.FirstOrDefault(s => s.UserSid == targetUser.Sid);
        bool isSessionActive = activeTargetSession != null;
        bool isSessionLocked = activeTargetSession?.IsLocked ?? false;

        var elapsedSec = activeTargetSession != null && !isSessionLocked ? (int)(DateTime.Now - activeTargetSession.LastTick).TotalSeconds : 0;
        var dailySec = Math.Max(0, (dailyRemaining * 60) - Math.Min(59, Math.Max(0, elapsedSec)));

        var nowTime = DateTime.Now.TimeOfDay;
        var curfewSec = int.MaxValue;
        if (limit != null)
        {
            var startSpan = limit.ScheduleStart.ToTimeSpan();
            var endSpan = limit.ScheduleEnd.ToTimeSpan();
            if (nowTime < startSpan || nowTime >= endSpan)
            {
                curfewSec = 0;
            }
            else
            {
                curfewSec = Math.Max(0, (int)(endSpan - nowTime).TotalSeconds);
            }
        }

        var remainingSeconds = Math.Min(dailySec, curfewSec);
        var remaining = (remainingSeconds + 59) / 60;
        var curfew = limit != null ? $"{limit.ScheduleStart:HH:mm} – {limit.ScheduleEnd:HH:mm}" : "08:00 – 22:00";

        var isOffline = !await TelegramBotService.CheckConnectivityAsync();
        var maxRequests = SettingsRepository.GetMaxDailyRequests();
        var countToday = GraceRequestRepository.GetTodayRequestCount(targetUser.Id, today);
        var hasPending = GraceRequestRepository.HasPendingRequest(targetUser.Id, today);
        var latestReq = GraceRequestRepository.GetTodayRequest(targetUser.Id, today);
        var lastOverallReq = GraceRequestRepository.GetLatestRequest(targetUser.Id);
        string? latestDeclineReason = null;
        DateTime? latestResolvedAt = null;
        if (lastOverallReq != null && string.Equals(lastOverallReq.Status, "DECLINED", StringComparison.OrdinalIgnoreCase))
        {
            latestDeclineReason = lastOverallReq.DeclineReason;
            latestResolvedAt = lastOverallReq.ResolvedAt;
        }

        var availableUsernames = UserRepository.GetAll().Where(u => u.IsRestricted).Select(u => u.Username).ToList();

        var baseLimit = LimitRepository.GetByUserId(targetUser.Id);
        var customSchedules = ScheduleRepository.GetWeeklySchedule(targetUser.Id);
        var upcomingExceptions = ScheduleExceptionRepository.GetUpcomingForUser(targetUser.Id, today);
        var defaultSummary = baseLimit != null
            ? $"{baseLimit.DailyMinutes}m ({baseLimit.ScheduleStart:HH:mm}–{baseLimit.ScheduleEnd:HH:mm})"
            : "120m (08:00–22:00)";

        var dayNames = new (DayOfWeek Day, string Code, string Name)[]
        {
            (DayOfWeek.Monday, "Sen", "Senin"),
            (DayOfWeek.Tuesday, "Sel", "Selasa"),
            (DayOfWeek.Wednesday, "Rab", "Rabu"),
            (DayOfWeek.Thursday, "Kam", "Kamis"),
            (DayOfWeek.Friday, "Jum", "Jumat"),
            (DayOfWeek.Saturday, "Sab", "Sabtu"),
            (DayOfWeek.Sunday, "Min", "Minggu")
        };

        var weeklySchedule = dayNames.Select(dn =>
        {
            var custom = customSchedules.FirstOrDefault(s => s.DayOfWeek == dn.Day);
            int mins = custom != null ? custom.DailyMinutes : (baseLimit?.DailyMinutes ?? 120);
            var start = custom != null ? custom.ScheduleStart : (baseLimit?.ScheduleStart ?? new TimeOnly(8, 0));
            var end = custom != null ? custom.ScheduleEnd : (baseLimit?.ScheduleEnd ?? new TimeOnly(22, 0));

            bool hasExc = false;
            string? excNote = null;
            if (dn.Day == dayOfWeek)
            {
                var todayExc = upcomingExceptions.FirstOrDefault(e => e.ExceptionDate == today);
                if (todayExc != null)
                {
                    hasExc = true;
                    mins = todayExc.DailyMinutes;
                    start = todayExc.ScheduleStart;
                    end = todayExc.ScheduleEnd;
                    excNote = "Pengecualian Hari Ini";
                }
            }

            return new ScheduleDayView(
                dn.Day,
                dn.Code,
                dn.Name,
                mins,
                $"{start:HH:mm} – {end:HH:mm}",
                custom != null,
                dn.Day == dayOfWeek,
                hasExc,
                excNote
            );
        }).ToList();

        var chatUrl = viaVps && SettingsRepository.Get("chat_enabled", "true") == "true" ? "/chat" : null;
        return new RequestStateDto(
            targetUser.Username,
            remaining,
            remainingSeconds,
            curfew,
            isOffline,
            countToday,
            maxRequests,
            hasPending,
            latestReq?.Status ?? lastOverallReq?.Status,
            latestDeclineReason,
            latestResolvedAt,
            weeklySchedule,
            SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"),
            isAdminTesting,
            availableUsernames,
            isSessionActive,
            isSessionLocked,
            defaultSummary,
            today.ToString("yyyy-MM-dd", System.Globalization.CultureInfo.InvariantCulture),
            viaVps,
            ChatUrl: chatUrl,
            AdminName: SettingsRepository.GetAdminName());
    }
}
