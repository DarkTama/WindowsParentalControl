using System.Text.Json;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;

namespace ParentalControl.Service.Web;

/// <summary>What happened to a child's time request: the HTTP answer, plus the status and code a queue ack needs.</summary>
public sealed class SubmitOutcome
{
    public int Status { get; private init; } = 200;
    public string? Code { get; private init; }
    public bool Created => Status == 200;
    private object? Payload { get; init; }
    private string Message { get; init; } = "";

    public static SubmitOutcome Fail(string code, string message, int status = 400, object? args = null) =>
        new() { Status = status, Code = code, Message = message, Payload = args };

    public static SubmitOutcome Offline() => new() { Status = 503 };

    public static SubmitOutcome Done(string message) => new() { Message = message };

    public IResult ToResult() =>
        Status == 503 && Code == null ? Results.StatusCode(StatusCodes.Status503ServiceUnavailable)
        : Created ? Results.Ok(new { success = true, message = Message })
        : ApiError.Result(Code!, Message, Status, Payload);
}

/// <summary>
/// The one place a child's time or schedule request is validated and stored. POST /api/request and the offline queue
/// both come through here, so a queued ask meets exactly the rules of a live one.
/// </summary>
public static class RequestSubmission
{
    /// <summary>Whether the parent can be reached. The checks replace it so they do not depend on the internet.</summary>
    public static Func<Task<bool>> Connectivity { get; set; } = TelegramBotService.CheckConnectivityAsync;

    /// <param name="forcedUser">
    /// When set, the request is for exactly this child: the body's username is ignored and nothing falls back to
    /// another child (a linked phone, a queued ask).
    /// </param>
    /// <param name="requireOnline">A live ask needs the internet to reach the parent; a queued one is stored and its alert retried.</param>
    public static async Task<SubmitOutcome> SubmitAsync(string body, string? forcedUser, bool requireOnline,
        SessionTracker sessionTracker, TelegramBotService telegram, Serilog.ILogger logger, long? queueSeq = null)
    {
        try
        {
            var doc = JsonDocument.Parse(body);
            var requestType = doc.RootElement.TryGetProperty("requestType", out var typeProp) ? typeProp.GetString() : "extension";
            var minutes = doc.RootElement.GetProperty("minutes").GetInt32();
            var reason = doc.RootElement.GetProperty("reason").GetString() ?? "";
            var requestedUser = forcedUser ?? (doc.RootElement.TryGetProperty("username", out var uProp) ? uProp.GetString() : null);

            if (string.Equals(requestType, "schedule_change", StringComparison.OrdinalIgnoreCase))
            {
                if (minutes <= 0 || minutes > 480 || string.IsNullOrWhiteSpace(reason))
                    return SubmitOutcome.Fail(ErrorCodes.RequestMinutesSchedule, "Jumlah menit tidak valid (1–480 menit) atau alasan harus diisi.");
            }
            else
            {
                if (minutes <= 0 || minutes > 120 || string.IsNullOrWhiteSpace(reason))
                    return SubmitOutcome.Fail(ErrorCodes.RequestMinutesExtension, "Jumlah menit tidak valid (1–120 menit) atau alasan harus diisi.");
            }

            var today = DateOnly.FromDateTime(DateTime.Now);

            var restrictedUsers = UserRepository.GetAll().Where(u => u.IsRestricted).ToList();
            User? user = null;

            if (!string.IsNullOrWhiteSpace(requestedUser))
                user = restrictedUsers.FirstOrDefault(u => string.Equals(u.Username, requestedUser, StringComparison.OrdinalIgnoreCase));

            if (forcedUser == null)
            {
                if (user == null)
                {
                    foreach (var s in sessionTracker.ActiveSessions.Values.ToList())
                    {
                        var u = UserRepository.GetBySid(s.UserSid);
                        if (u != null && u.IsRestricted) { user = u; break; }
                    }
                }
                user ??= restrictedUsers.FirstOrDefault();
            }

            if (user == null)
                return SubmitOutcome.Fail(ErrorCodes.RequestNoChild, "Pengguna terbatas tidak ditemukan.");

            var maxRequests = SettingsRepository.GetMaxDailyRequests();
            if (maxRequests <= 0)
                return SubmitOutcome.Fail(ErrorCodes.RequestDisabled, "Permintaan tambahan waktu dinonaktifkan oleh administrator.");

            if (GraceRequestRepository.HasPendingRequest(user.Id, today))
                return SubmitOutcome.Fail(ErrorCodes.RequestPending, "Anda masih memiliki permintaan yang sedang menunggu keputusan administrator.");

            var countToday = GraceRequestRepository.GetTodayRequestCount(user.Id, today);
            if (countToday >= maxRequests)
                return SubmitOutcome.Fail(ErrorCodes.RequestLimitReached, $"Anda telah mencapai batas maksimal ({maxRequests}) permintaan untuk hari ini.", args: new { max = maxRequests });

            if (requireOnline && !await Connectivity())
                return SubmitOutcome.Offline();

            if (string.Equals(requestType, "schedule_change", StringComparison.OrdinalIgnoreCase))
            {
                var targetDateStr = doc.RootElement.GetProperty("targetDate").GetString();
                if (!DateOnly.TryParse(targetDateStr, out var targetDate))
                    return SubmitOutcome.Fail(ErrorCodes.RequestBadDate, "Tanggal sasaran tidak valid.");

                var startStr = doc.RootElement.TryGetProperty("requestedStart", out var sProp) ? sProp.GetString() : null;
                var endStr = doc.RootElement.TryGetProperty("requestedEnd", out var eProp) ? eProp.GetString() : null;
                TimeOnly? start = !string.IsNullOrEmpty(startStr) && TimeInput.TryParse(startStr, out var sVal) ? sVal : null;
                TimeOnly? end = !string.IsNullOrEmpty(endStr) && TimeInput.TryParse(endStr, out var eVal) ? eVal : null;

                var req = GraceRequestRepository.CreateScheduleChange(user.Id, today, targetDate, minutes, start, end, reason, queueSeq);
                _ = telegram.SendGraceRequestAlertAsync(req, user.Username);
                _ = Chat.ChatBridge.UpsertCard(req, queueSeq: queueSeq);
                return SubmitOutcome.Done($"Pengajuan jadwal baru untuk {targetDate:dd/MM/yyyy} ({minutes}m) berhasil dikirim ke {SettingsRepository.GetAdminName()}.");
            }
            else
            {
                var req = GraceRequestRepository.Create(user.Id, today, minutes, reason, queueSeq);
                _ = telegram.SendGraceRequestAlertAsync(req, user.Username);
                _ = Chat.ChatBridge.UpsertCard(req, queueSeq: queueSeq);
                return SubmitOutcome.Done($"Permintaan tambahan waktu +{minutes} menit berhasil dikirim ke {SettingsRepository.GetAdminName()}.");
            }
        }
        catch (Exception ex)
        {
            logger.Error(ex, "Failed to process grace request submission");
            return SubmitOutcome.Fail(ErrorCodes.RequestInvalid, "Permintaan tidak valid.");
        }
    }
}
