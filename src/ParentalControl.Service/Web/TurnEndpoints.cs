using System.Globalization;
using System.Net;
using System.Text.Json;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Core.Services;
using ParentalControl.Core.Turns;
using ParentalControl.Service.Tunnel;

namespace ParentalControl.Service.Web;

public static class TurnEndpoints
{
    private const int MaxReasonLength = 200;

    public static void MapTurnEndpoints(this WebApplication app, Func<HttpContext, bool> checkAuth,
        SessionTracker tracker, TelegramBotService telegram, Serilog.ILogger logger)
    {
        // Child portal. No sign-in, like /api/request.
        app.MapGet("/api/turn/state", (HttpContext ctx) =>
        {
            ctx.Response.Headers.CacheControl = "no-store";

            var now = DateTime.Now;
            var children = Children();
            var me = Find(children, ctx.ClaimedUsername(ctx.Request.Query["user"].ToString()));
            var active = tracker.GetConsoleUser()?.Id;
            var board = TurnService.Board(active, now);
            var code = Refusal(me, active, now);
            var request = me == null ? null : NewestOfToday(me.Id, now);

            return Results.Json(new
            {
                children = children.Select(c => c.Username),
                me = me?.Username,
                holder = Name(board.NowUserId),
                next = Name(board.NextUserId),
                nextAt = Clock(board.NextAt),
                canAsk = code == null,
                code,
                request = request == null ? null : new
                {
                    id = request.Id,
                    status = request.Status.ToString(),
                    lockSeconds = LockSeconds(request, now),
                    answerSeconds = AnswerSeconds(request, now),
                    holder = Name(request.HolderId),
                    declineReason = request.DeclineReason
                }
            });
        });

        app.MapPost("/api/turn", async (HttpContext ctx) =>
        {
            if (await ReadBodyAsync(ctx) is not { } body) return InvalidPayload();

            var requester = Find(Children(), ctx.ClaimedUsername(Text(body, "username")));
            var holder = tracker.GetConsoleUser();
            var result = TurnService.Create(requester?.Id ?? 0, holder?.Id, DateTime.Now);
            if (result.Request is not { } request)
                return ApiError.Result(result.ErrorCode!, RefusalText(result.ErrorCode!));

            EventRepository.LogEvent(requester!.Sid, EventType.TURN_REQUESTED,
                $"Turn request #{request.Id}: {requester.Username} asked {holder!.Username}");
            logger.Information("Turn requested by {Requester} from {Holder} ({Status})",
                requester.Username, holder.Username, request.Status);

            // The popup comes from the agent in the holder's session, which has to be on screen to matter.
            foreach (var session in SessionManager.GetUnlockedSessions().Where(s => s.Sid == holder.Sid))
                tracker.EnsureAgentRunning(session.SessionId);

            return Results.Ok(new { success = true, requestId = request.Id, status = request.Status.ToString() });
        });

        app.MapPost("/api/turn/cancel", async (HttpContext ctx) =>
        {
            if (await ReadBodyAsync(ctx) is not { } body || Number(body, "requestId") is not { } id) return InvalidPayload();

            var requester = Find(Children(), ctx.ClaimedUsername(Text(body, "username")));
            if (requester == null)
                return ApiError.Result(ErrorCodes.TurnUnknownChild, RefusalText(ErrorCodes.TurnUnknownChild));

            return TurnService.Cancel(id, requester.Id, DateTime.Now) ? Results.Ok(new { success = true }) : Gone();
        });

        // The holder's answer from the session agent. This PC only, so no phone can answer for the holder.
        app.MapPost("/api/agent/turn/respond", async (HttpContext ctx) =>
        {
            var address = ctx.Connection.RemoteIpAddress;
            if (address == null || !IPAddress.IsLoopback(address)) return Results.StatusCode(StatusCodes.Status403Forbidden);

            if (await ReadBodyAsync(ctx) is not { } body || Number(body, "requestId") is not { } id) return InvalidPayload();

            var holder = Find(Children(), Text(body, "username"));
            return TurnService.Answer(id, holder?.Id ?? 0, Text(body, "answer") ?? "", DateTime.Now)
                ? Results.Ok(new { success = true })
                : Gone();
        });

        app.MapPost("/api/admin/turn/resolve", async (HttpContext ctx) =>
        {
            if (!checkAuth(ctx)) return Results.Unauthorized();
            if (await ReadBodyAsync(ctx) is not { } body || Number(body, "requestId") is not { } id) return InvalidPayload();

            var action = Text(body, "action");
            if (action is not ("approve" or "decline" or "release"))
                return Results.BadRequest(new { error = "action must be approve, decline or release" });

            int? minutes = null;
            if (body.TryGetProperty("minutes", out var m) && m.ValueKind != JsonValueKind.Null)
            {
                minutes = Number(body, "minutes");
                if (minutes is not (>= 0 and <= 60)) return Results.BadRequest(new { error = "minutes must be 0 to 60" });
            }

            var reason = Text(body, "reason")?.Trim();
            if (string.IsNullOrEmpty(reason)) reason = null;
            else if (reason.Length > MaxReasonLength) reason = reason[..MaxReasonLength];

            var cancelCountdown = body.TryGetProperty("cancelCountdown", out var c) && c.ValueKind == JsonValueKind.True;

            if (TurnRequestRepository.GetById(id) == null) return Results.NotFound();
            return TurnService.Decide(id, action, minutes, reason, DateTime.Now, cancelCountdown)
                ? Results.Ok(new { success = true })
                : ApiError.Result(ErrorCodes.TurnGone, "Request already decided", StatusCodes.Status409Conflict);
        });
    }

    /// <summary>The agent's view: the holder's request that still wants something from them.</summary>
    internal static AgentTurn? ForHolder(int userId, DateTime now)
    {
        var row = TurnRequestRepository.GetLive().FirstOrDefault(r =>
            r.HolderId == userId && r.CreatedAt.Date == now.Date
            && (r.Status == TurnStatus.COUNTDOWN || (r.Status == TurnStatus.ASKING && now < r.AnswerBy)));

        return row == null ? null : new AgentTurn(row.Id, row.Status.ToString(), Name(row.RequesterId) ?? "",
            row.DecidedBy == "schedule", AnswerSeconds(row, now), LockSeconds(row, now));
    }

    /// <summary>"Who now, who next" by name.</summary>
    internal static BoardView Board(int? activeUserId, DateTime now)
    {
        var board = TurnService.Board(activeUserId, now);
        return new BoardView(Name(board.NowUserId), Name(board.NextUserId), Clock(board.NextAt));
    }

    /// <summary>Today's requests that are not closed, for the parent.</summary>
    internal static IEnumerable<object> LiveTurns(DateTime now) =>
        TurnRequestRepository.GetLive().Where(r => r.CreatedAt.Date == now.Date).Select(r => new
        {
            id = r.Id,
            status = r.Status.ToString(),
            requester = Name(r.RequesterId),
            holder = Name(r.HolderId),
            escalationReason = r.EscalationReason,
            createdAt = Clock(TimeOnly.FromDateTime(r.CreatedAt)),
            lockAt = r.LockAt is { } at ? Clock(TimeOnly.FromDateTime(at)) : null
        }).ToList();

    internal sealed record AgentTurn(int Id, string Status, string Requester, bool Forced, int AnswerSeconds, int LockSeconds);

    internal sealed record BoardView(string? Now, string? Next, string? NextAt);

    private static List<User> Children() => UserRepository.GetAll().Where(u => u.IsRestricted).ToList();

    private static User? Find(IEnumerable<User> children, string? username) =>
        children.FirstOrDefault(u => string.Equals(u.Username, username, StringComparison.OrdinalIgnoreCase));

    private static string? Name(int? userId) => userId is { } id ? UserRepository.GetById(id)?.Username : null;

    private static string? Clock(TimeOnly? time) => time?.ToString("HH:mm", CultureInfo.InvariantCulture);

    private static int LockSeconds(TurnRequest row, DateTime now) =>
        row.Status == TurnStatus.COUNTDOWN && row.LockAt is { } at ? Math.Max(0, (int)Math.Ceiling((at - now).TotalSeconds)) : 0;

    private static int AnswerSeconds(TurnRequest row, DateTime now) =>
        row.Status == TurnStatus.ASKING ? Math.Max(0, (int)Math.Ceiling((row.AnswerBy - now).TotalSeconds)) : 0;

    /// <summary>Why TurnService.Create would refuse right now (same order), or null. Asking is not done here.</summary>
    private static string? Refusal(User? me, int? activeUserId, DateTime now)
    {
        if (me == null) return ErrorCodes.TurnUnknownChild;
        if (activeUserId is not { } holderId) return ErrorCodes.TurnNoHolder;
        if (UserRepository.GetById(holderId)?.IsRestricted != true) return ErrorCodes.TurnHolderNotChild;
        if (holderId == me.Id) return ErrorCodes.TurnSameChild;
        if (!TurnRules.SlotNow(me.Id, now).CanUse) return ErrorCodes.TurnNotYourTime;
        if (TurnRequestRepository.GetLive().Any(r => r.Status != TurnStatus.HANDOVER && r.CreatedAt.Date == now.Date))
            return ErrorCodes.TurnAlreadyOpen;
        if (TurnRequestRepository.LastDeclined(me.Id)?.ResolvedAt is { } declined && now - declined < TimeSpan.FromMinutes(15))
            return ErrorCodes.TurnCooldown;
        return null;
    }

    /// <summary>The child's newest request of today, closed ones included.</summary>
    private static TurnRequest? NewestOfToday(int requesterId, DateTime now)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "SELECT id FROM turn_requests WHERE requester_id = @requester AND created_at >= @today ORDER BY id DESC LIMIT 1";
        cmd.Parameters.AddWithValue("@requester", requesterId);
        cmd.Parameters.AddWithValue("@today", now.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture));
        return cmd.ExecuteScalar() is long id ? TurnRequestRepository.GetById((int)id) : null;
    }

    private static string RefusalText(string code) => code switch
    {
        ErrorCodes.TurnNoHolder => "PC sedang tidak dipakai. Silakan langsung masuk.",
        ErrorCodes.TurnHolderNotChild => $"PC sedang dipakai {SettingsRepository.GetAdminName()}.",
        ErrorCodes.TurnSameChild => "Sekarang memang giliran Anda.",
        ErrorCodes.TurnNotYourTime => "Saat ini bukan jam Anda atau waktu Anda sudah habis.",
        ErrorCodes.TurnAlreadyOpen => "Masih ada permintaan giliran yang belum selesai.",
        ErrorCodes.TurnCooldown => $"{SettingsRepository.GetAdminName()} baru saja menolak. Coba lagi beberapa menit lagi.",
        ErrorCodes.TurnGone => "Permintaan giliran ini sudah tidak berlaku.",
        _ => "Anak tidak ditemukan."
    };

    private static IResult Gone() =>
        ApiError.Result(ErrorCodes.TurnGone, RefusalText(ErrorCodes.TurnGone), StatusCodes.Status409Conflict);

    private static IResult InvalidPayload() => Results.BadRequest(new { error = "Invalid payload" });

    private static async Task<JsonElement?> ReadBodyAsync(HttpContext ctx)
    {
        try
        {
            using var doc = await JsonDocument.ParseAsync(ctx.Request.Body);
            return doc.RootElement.ValueKind == JsonValueKind.Object ? doc.RootElement.Clone() : null;
        }
        catch (JsonException)
        {
            return null;
        }
    }

    private static string? Text(JsonElement body, string name) =>
        body.TryGetProperty(name, out var value) && value.ValueKind == JsonValueKind.String ? value.GetString() : null;

    private static int? Number(JsonElement body, string name) =>
        body.TryGetProperty(name, out var value) && value.ValueKind == JsonValueKind.Number && value.TryGetInt32(out var number)
            ? number
            : null;
}
