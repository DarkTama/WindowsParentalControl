using ParentalControl.Core.Links;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Core.Security;
using ParentalControl.Core.Services;
using ParentalControl.Core;
using ParentalControl.Service.Chat;
using ParentalControl.Service.Tunnel;

namespace ParentalControl.Service.Web;

public sealed class WebServerHost : BackgroundService
{
    private readonly SessionTracker _sessionTracker;
    private readonly TelegramBotService _telegramBotService;
    private readonly Serilog.ILogger _logger;
    private readonly System.Collections.Concurrent.ConcurrentDictionary<string, (string ProcessName, string WindowTitle, DateTime LastSeen)> _liveActivities = new(StringComparer.OrdinalIgnoreCase);
    private readonly System.Collections.Concurrent.ConcurrentDictionary<string, CaptureCommandState> _captureStates = new(StringComparer.OrdinalIgnoreCase);
    public static event Action<ScreenCaptureRecord>? OnCaptureReceived;
    public WebServerHost(SessionTracker sessionTracker, TelegramBotService telegramBotService, Serilog.ILogger logger)
    {
        _sessionTracker = sessionTracker;
        _telegramBotService = telegramBotService;
        _logger = logger;
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        var builder = WebApplication.CreateBuilder();

        var port = WebAddress.Port(Environment.GetEnvironmentVariable("PARENTAL_CONTROL_WEB_PORT"));

        builder.WebHost.ConfigureKestrel(options =>
        {
            options.ListenAnyIP(port);
        });

        builder.Services.AddRouting();

        var app = builder.Build();

        // First: decide what the X-PC-* headers are worth, then refuse what no tunnelled caller may reach.
        app.UseTunnelGate();
        app.UseTunnelPolicy();

        app.UseStaticFiles(new StaticFileOptions
        {
            FileProvider = WebAssets.Provider,
            RequestPath = "/assets",
            // Revalidate every time, so an updated service is never paired with stale modules.
            OnPrepareResponse = ctx => ctx.Context.Response.Headers.CacheControl = "no-cache"
        });

        // Setup Telegram Bot command hooks
        TelegramBotService.OnCaptureRequested = async (userArg) =>
        {
            string targetUsername;
            if (!string.IsNullOrWhiteSpace(userArg))
            {
                targetUsername = userArg;
            }
            else
            {
                var activeSessions = _sessionTracker.ActiveSessions.Values.Where(s => !s.IsLocked).ToList();
                var firstRestricted = activeSessions.Select(s => UserRepository.GetBySid(s.UserSid)).FirstOrDefault(u => u != null && u.IsRestricted);
                if (firstRestricted == null) return null;
                targetUsername = firstRestricted.Username;
            }
            return await TriggerCaptureAndWaitAsync(targetUsername, "TELEGRAM", 15);
        };

        TelegramBotService.OnStatusRequested = () =>
        {
            var restrictedUsers = UserRepository.GetAll().Where(u => u.IsRestricted).ToList();
            if (restrictedUsers.Count == 0) return Task.FromResult("ℹ️ Belum ada akun pengguna terbatas yang terdaftar.");

            var sb = new StringBuilder();
            sb.AppendLine("📊 *Status Screen Time Hari Ini:*\n");
            var today = DateOnly.FromDateTime(DateTime.Now);
            var dayOfWeek = DateTime.Now.DayOfWeek;

            foreach (var u in restrictedUsers)
            {
                var limit = ScheduleRepository.GetEffectiveLimit(u.Id, dayOfWeek, today);
                var usage = UsageRepository.GetUsage(u.Id, today);
                var totalAllowed = ChildAllowance.Total(u, limit?.DailyMinutes ?? 120, usage).Total;
                var used = usage?.MinutesUsed ?? 0;
                var remaining = Math.Max(0, totalAllowed - used);

                var session = _sessionTracker.ActiveSessions.Values.FirstOrDefault(s => s.UserSid == u.Sid);
                var isOnline = session != null;
                var isLocked = session?.IsLocked ?? false;

                string stateText;
                if (!isOnline) stateText = "⚫ Offline";
                else if (isLocked) stateText = "🔒 Terkunci (Dijeda)";
                else stateText = "🟢 Aktif di desktop";

                sb.AppendLine($"👤 *{u.Username}* ({stateText})");
                sb.AppendLine($"   ⏳ Sisa: *{remaining}m* / {totalAllowed}m (Terpakai: {used}m)");
                if (limit != null)
                {
                    sb.AppendLine($"   🌙 Jam Malam: `{limit.ScheduleStart:HH:mm} – {limit.ScheduleEnd:HH:mm}`");
                }

                if (_liveActivities.TryGetValue(u.Username, out var act) && (DateTime.Now - act.LastSeen).TotalMinutes < 2)
                {
                    sb.AppendLine($"   🎮 Sedang membuka: `{act.ProcessName}`");
                }
                sb.AppendLine();
            }
            return Task.FromResult(sb.ToString());
        };

        TelegramBotService.OnPromptDispatchRequested = (targetUsername, message, urgency, targetDisplay, customOptions) =>
        {
            var user = UserRepository.GetByUsername(targetUsername)
                ?? UserRepository.GetAll().FirstOrDefault(u => u.Username.Equals(targetUsername, StringComparison.OrdinalIgnoreCase));
            if (user == null)
            {
                return Task.FromResult((false, $"Pengguna '{targetUsername}' tidak ditemukan."));
            }

            var promptId = SessionPromptRepository.Create(user.Sid, user.Username, message, urgency, targetDisplay, customOptions);
            EventRepository.LogEvent(user.Sid, EventType.PROMPT_SENT, $"Pesan interaktif dikirim ke {user.Username}: \"{message}\" (Prioritas: {urgency})");

            var activeSession = SessionManager.GetConnectedSessions().FirstOrDefault(s => s.Sid == user.Sid);
            if (activeSession.Sid != null)
            {
                _sessionTracker.EnsureAgentRunning(activeSession.SessionId);
            }

            return Task.FromResult((true, string.Empty));
        };

        TelegramBotService.OnLockSessionRequested = (sessionId) =>
        {
            if (sessionId > 0)
            {
                SessionManager.LockSession(sessionId);
            }
            var consoleId = SessionManager.GetActiveConsoleSessionId();
            if (consoleId >= 0 && consoleId != sessionId)
            {
                SessionManager.LockSession(consoleId);
            }
            return Task.FromResult(true);
        };

        TelegramBotService.OnGrantBonusMinutesRequested = (targetUsername, minutes) =>
        {
            var user = UserRepository.GetByUsername(targetUsername)
                ?? UserRepository.GetAll().FirstOrDefault(u => u.Username.Equals(targetUsername, StringComparison.OrdinalIgnoreCase));
            if (user != null)
            {
                var result = BonusGrant.Grant(user.Id, minutes, DateTime.Now);
                EventRepository.LogEvent(user.Sid, EventType.LOGIN, $"Admin menambahkan +{minutes}m via Telegram{result.UntilText}");
                return Task.FromResult(true);
            }
            return Task.FromResult(false);
        };

        TelegramBotService.OnGetActiveSessionsRequested = () =>
        {
            // A Win+L locked child can still be sent a message, so this is not the tracker's unlocked list.
            var list = SessionManager.GetConnectedSessions()
                .Where(s => s.Sid != null)
                .Select(s => (s.SessionId, s.Username, s.Sid!))
                .ToList();
            return Task.FromResult(list);
        };

        app.MapGet("/", () => Results.Redirect("/request"));

        // User Grace Request Portal
        app.MapGet("/request", () => WebAssets.Html("request/index.html"));

        app.MapGet("/api/request/state", async (HttpContext ctx) =>
        {
            var isAdmin = IsAdminAuthenticated(ctx);
            var (user, isAdminTesting) = RequestState.ResolveRequestUser(ctx, _sessionTracker, isAdmin);
            ctx.Response.Headers.CacheControl = "no-store";
            if (user != null) return Results.Json(await RequestState.BuildAsync(user, isAdminTesting, _sessionTracker, ctx.TunnelIdentity() is { Role: "child" }));

            // Unidentified caller: never reveal the list of family names unless this is a valid admin session.
            return Results.Json(new
            {
                username = (string?)null,
                availableUsers = isAdmin
                    ? UserRepository.GetAll().Where(u => u.IsRestricted).Select(u => u.Username).ToArray()
                    : Array.Empty<string>(),
                languagePreset = SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"),
                vpsPaired = SettingsRepository.IsVpsEnabled(),
                viaVps = ctx.TunnelIdentity() is { Role: "child" }
            });
        });

        // User Grace Request Submission API. The offline queue submits through the same RequestSubmission.
        app.MapPost("/api/request", async (HttpContext ctx) =>
        {
            string body;
            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                body = await reader.ReadToEndAsync();
            }
            catch (Exception ex)
            {
                _logger.Error(ex, "Failed to read grace request body");
                return ApiError.Result(ErrorCodes.RequestInvalid, "Permintaan tidak valid.");
            }

            // A linked phone always asks as its own child, whatever the body says.
            string? forced = ctx.TunnelIdentity() is { Role: "child" } ? ctx.ClaimedUsername(null) : null;
            return (await RequestSubmission.SubmitAsync(body, forced, true, _sessionTracker, _telegramBotService, _logger)).ToResult();
        });

        // Agent Status API (polled by ParentalControl.Agent running in standard user session)
        app.MapGet("/api/agent/status", (HttpContext ctx) =>
        {
            var username = ctx.Request.Query["user"].ToString();
            if (string.IsNullOrWhiteSpace(username))
            {
                return Results.BadRequest(new { error = "Parameter 'user' harus diisi." });
            }

            var user = UserRepository.GetByUsername(username);

            object? activePromptObj = null;
            var activePrompt = SessionPromptRepository.GetActivePrompt(username);
            if (activePrompt != null)
            {
                List<string> optionsList;
                if (!string.IsNullOrWhiteSpace(activePrompt.CustomOptions))
                {
                    optionsList = activePrompt.CustomOptions.Split('|', StringSplitOptions.RemoveEmptyEntries)
                        .Select(s => s.Trim()).Where(s => !string.IsNullOrEmpty(s)).ToList();
                }
                else
                {
                    optionsList = SettingsRepository.GetPromptResponsePresets();
                }

                activePromptObj = new
                {
                    id = activePrompt.Id,
                    message = activePrompt.Message,
                    urgency = activePrompt.Urgency,
                    targetDisplay = activePrompt.TargetDisplay,
                    timeoutSeconds = 120,
                    options = optionsList
                };
            }

            if (user == null || !user.IsRestricted)
            {
                return Results.Ok(new
                {
                    username,
                    isRestricted = false,
                    remainingSeconds = 0,
                    curfew = "Akun tidak dibatasi",
                    isLocked = false,
                    language = SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"),
                    adminName = SettingsRepository.GetAdminName(),
                    activePrompt = activePromptObj
                });
            }

            var today = DateOnly.FromDateTime(DateTime.Now);
            var dayOfWeek = DateTime.Now.DayOfWeek;
            var limit = ScheduleRepository.GetEffectiveLimit(user.Id, dayOfWeek, today);
            var usage = UsageRepository.GetUsage(user.Id, today);
            var totalAllowed = ChildAllowance.Total(user, limit?.DailyMinutes ?? 120, usage).Total;
            var used = usage?.MinutesUsed ?? 0;
            var remMinutes = Math.Max(0, totalAllowed - used);

            var sessions = _sessionTracker.ActiveSessions.Values.ToList();
            var session = sessions.FirstOrDefault(s => s.UserSid == user.Sid);
            var isLocked = session?.IsLocked ?? false;
            var elapsedSec = session != null && !isLocked ? (int)(DateTime.Now - session.LastTick).TotalSeconds : 0;
            var dailySec = Math.Max(0, (remMinutes * 60) - Math.Min(59, Math.Max(0, elapsedSec)));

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
            var isCurfewClamped = curfewSec < dailySec;

            // The Agent polling proves it is alive: the cover locks the session when it stops.
            LinkEnforcement.RecordAgentPoll(LinkEndpoints.ResolveCallerSid(ctx) is { Length: > 0 } caller && string.Equals(caller, user.Sid, StringComparison.OrdinalIgnoreCase) ? caller : user.Sid);
            var link = LinkEnforcement.Status(user, limit, usage);

            var turn = TurnEndpoints.ForHolder(user.Id, DateTime.Now);
            // The countdown on the widget never runs past the moment the turn passes.
            if (turn is { Status: "COUNTDOWN" }) remainingSeconds = Math.Min(remainingSeconds, turn.LockSeconds);
            var turnBoard = UserRepository.GetAll().Count(u => u.IsRestricted) < 2
                ? null
                : TurnEndpoints.Board(_sessionTracker.GetConsoleUser()?.Id, DateTime.Now);

            var latestReq = GraceRequestRepository.GetLatestRequest(user.Id);
            int? lastDeclinedId = null;
            string? lastDeclinedReason = null;
            DateTime? lastDeclinedTime = null;
            if (latestReq != null && string.Equals(latestReq.Status, "DECLINED", StringComparison.OrdinalIgnoreCase))
            {
                lastDeclinedId = latestReq.Id;
                lastDeclinedReason = latestReq.DeclineReason;
                lastDeclinedTime = latestReq.ResolvedAt;
            }

            var curfew = limit != null ? $"{limit.ScheduleStart:HH:mm} – {limit.ScheduleEnd:HH:mm}" : "08:00 – 22:00";

            var captureRequested = false;
            var watchInterval = 0;
            if (_captureStates.TryGetValue(user.Username, out var capState))
            {
                if (capState.WatchMode && DateTime.Now < capState.WatchExpiresAt)
                {
                    watchInterval = 10;
                }
                if (capState.CaptureRequested)
                {
                    captureRequested = true;
                    capState.CaptureRequested = false;
                }
            }

            return Results.Ok(new
            {
                username = user.Username,
                isRestricted = true,
                remainingSeconds,
                curfew,
                isLocked,
                isCurfewClamped,
                lastDeclinedId,
                lastDeclinedReason,
                lastDeclinedTime,
                captureRequested,
                watchIntervalSeconds = watchInterval,
                language = SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"),
                adminName = SettingsRepository.GetAdminName(),
                activePrompt = activePromptObj,
                turn,
                turnBoard,
                vpsConnected = LinkEndpoints.Rpc() is { Connected: true },
                link
            });
        });

        // Agent Interactive Prompt Response API
        app.MapPost("/api/agent/prompt/respond", async (HttpContext ctx) =>
        {
            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var body = await reader.ReadToEndAsync();
                var doc = JsonDocument.Parse(body);
                var promptId = doc.RootElement.GetProperty("promptId").GetInt32();
                var response = doc.RootElement.GetProperty("response").GetString() ?? "YES";
                var reason = doc.RootElement.TryGetProperty("reason", out var r) ? r.GetString() : null;
                var turnaroundSeconds = doc.RootElement.TryGetProperty("turnaroundSeconds", out var ts) ? ts.GetInt32() : 0;

                var prompt = SessionPromptRepository.GetById(promptId);
                if (prompt == null)
                {
                    return Results.NotFound(new { error = "Pesan prompt tidak ditemukan." });
                }

                var resolved = SessionPromptRepository.ResolvePrompt(promptId, response, reason, turnaroundSeconds);
                if (!resolved)
                {
                    return Results.BadRequest(new { error = "Pesan prompt sudah pernah dijawab." });
                }

                if (response.Equals("YES", StringComparison.OrdinalIgnoreCase))
                {
                    EventRepository.LogEvent(prompt.UserSid, EventType.PROMPT_ANSWERED, $"Prompt #{promptId} dijawab (YA) dalam {turnaroundSeconds}s");
                }
                else if (response.Equals("TIMEOUT", StringComparison.OrdinalIgnoreCase))
                {
                    EventRepository.LogEvent(prompt.UserSid, EventType.PROMPT_TIMEOUT, $"Prompt #{promptId} tidak dijawab (Timeout {turnaroundSeconds}s)");
                }
                else
                {
                    var reasonDesc = !string.IsNullOrWhiteSpace(reason) ? $": \"{reason}\"" : "";
                    EventRepository.LogEvent(prompt.UserSid, EventType.PROMPT_ANSWERED, $"Prompt #{promptId} dijawab (TIDAK){reasonDesc} dalam {turnaroundSeconds}s");
                }

                prompt.Response = response;
                prompt.ResponseReason = reason;
                prompt.TurnaroundSeconds = turnaroundSeconds;
                prompt.Status = response.Equals("TIMEOUT", StringComparison.OrdinalIgnoreCase) ? "TIMEOUT" : "ANSWERED";

                var session = _sessionTracker.ActiveSessions.Values.FirstOrDefault(s => s.UserSid == prompt.UserSid);
                var sessionId = session?.SessionId;

                _ = Task.Run(async () =>
                {
                    try
                    {
                        await _telegramBotService.SendPromptResponseAlertAsync(prompt, sessionId);
                    }
                    catch (Exception ex)
                    {
                        _logger.Error(ex, "Failed to send prompt response alert to Telegram");
                    }
                });

                return Results.Ok(new { success = true });
            }
            catch (Exception ex)
            {
                _logger.Error(ex, "Error processing prompt response");
                return Results.BadRequest(new { error = ex.Message });
            }
        });

        // Agent Activity Reporting API (posted by ParentalControl.Agent to record foreground window)
        app.MapPost("/api/agent/activity", async (HttpContext ctx) =>
        {
            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var body = await reader.ReadToEndAsync();
                var doc = JsonDocument.Parse(body);
                var username = doc.RootElement.GetProperty("username").GetString();
                var processName = doc.RootElement.GetProperty("processName").GetString();
                var windowTitle = doc.RootElement.TryGetProperty("windowTitle", out var wt) ? wt.GetString() ?? "" : "";
                var durationSeconds = 20;
                if (doc.RootElement.TryGetProperty("durationSeconds", out var dsProp) && dsProp.TryGetInt32(out var dsVal) && dsVal > 0)
                {
                    durationSeconds = Math.Clamp(dsVal, 1, 300);
                }

                if (string.IsNullOrWhiteSpace(username) || string.IsNullOrWhiteSpace(processName))
                {
                    return Results.BadRequest();
                }

                var user = UserRepository.GetByUsername(username);
                if (user != null && user.IsRestricted)
                {
                    var isSessionLocked = _sessionTracker.ActiveSessions.Values
                        .Any(s => string.Equals(s.Username, username, StringComparison.OrdinalIgnoreCase) && s.IsLocked);

                    if (isSessionLocked)
                    {
                        return Results.Ok(new { success = true, skipped = "session_locked" });
                    }

                    _liveActivities[user.Username] = (processName, windowTitle, DateTime.Now);
                    var today = DateOnly.FromDateTime(DateTime.Now);
                    AppUsageRepository.AddSeconds(user.Id, today, processName, windowTitle, durationSeconds);
                }

                return Results.Ok(new { success = true });
            }
            catch
            {
                return Results.BadRequest();
            }
        });

        // Agent Silent Screen Capture Upload API
        app.MapPost("/api/agent/capture", async (HttpContext ctx) =>
        {
            var username = ctx.Request.Headers["X-User"].ToString();
            var trigger = ctx.Request.Headers["X-Trigger"].ToString();
            if (string.IsNullOrWhiteSpace(trigger)) trigger = "MANUAL";
            int.TryParse(ctx.Request.Headers["X-Width"], out var width);
            int.TryParse(ctx.Request.Headers["X-Height"], out var height);

            if (string.IsNullOrWhiteSpace(username))
            {
                return Results.BadRequest(new { error = "Header X-User is required." });
            }

            var user = UserRepository.GetByUsername(username);
            if (user == null)
            {
                return Results.NotFound(new { error = "User not found." });
            }

            var userCapturesDir = Path.Combine(DatabaseManager.CapturesDirectory, user.Id.ToString());
            if (!Directory.Exists(userCapturesDir))
            {
                Directory.CreateDirectory(userCapturesDir);
            }

            var fileName = $"{DateTime.Now:yyyyMMdd_HHmmss}_{Guid.NewGuid():N}.jpg";
            var filePath = Path.Combine(userCapturesDir, fileName);

            using (var fs = new FileStream(filePath, FileMode.Create, FileAccess.Write, FileShare.None))
            {
                await ctx.Request.Body.CopyToAsync(fs);
            }

            var fi = new FileInfo(filePath);
            var record = new ScreenCaptureRecord
            {
                UserId = user.Id,
                Timestamp = DateTime.Now,
                FilePath = filePath,
                Width = width > 0 ? width : 1920,
                Height = height > 0 ? height : 1080,
                FileSizeBytes = fi.Length,
                TriggerType = trigger,
                AdminIp = ctx.Connection.RemoteIpAddress?.ToString()
            };

            record = ScreenCaptureRepository.Add(record);
            _logger.Information("Screen capture recorded for {Username} ({Width}x{Height}, {Bytes} bytes, Trigger: {Trigger})",
                user.Username, record.Width, record.Height, record.FileSizeBytes, record.TriggerType);

            OnCaptureReceived?.Invoke(record);

            return Results.Ok(new { id = record.Id, path = record.FilePath });
        });

        // Web Admin Page
        app.MapGet("/admin", (HttpContext ctx) =>
        {
            var isTotpEnabled = SettingsRepository.Get(SettingsRepository.KeyTotpEnabled, "false") == "true";

            if (isTotpEnabled && !IsAdminAuthenticated(ctx))
            {
                return WebAssets.Html("admin/login.html");
            }

            // The version badge is the one server-filled value on the page.
            using var page = new StreamReader(WebAssets.Provider.GetFileInfo("admin/index.html").CreateReadStream());
            ctx.Response.Headers.CacheControl = "no-cache";
            return Results.Content(page.ReadToEnd().Replace("__APP_VERSION__", AppVersion.DisplayName), "text/html; charset=utf-8");
        });

        // Web Admin Login API
        app.MapPost("/api/admin/login", async (HttpContext ctx) =>
        {
            var ip = ctx.Connection.RemoteIpAddress?.ToString() ?? "unknown";
            if (!LoginThrottle.TryAcquire(ip))
            {
                ctx.Response.Headers.RetryAfter = ((int)LoginThrottle.Window.TotalSeconds).ToString();
                // A form post lands on this page, so send it back to the login page with the message.
                return Results.Content("<!doctype html><meta charset=\"utf-8\"><meta http-equiv=\"refresh\" content=\"0;url=/admin?error=2\">",
                    "text/html; charset=utf-8", statusCode: StatusCodes.Status429TooManyRequests);
            }

            string? code = null;
            var remember = false;
            if (ctx.Request.HasFormContentType)
            {
                var form = await ctx.Request.ReadFormAsync();
                code = form["code"].ToString();
                remember = form["remember"].ToString() == "1";
            }
            else
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var doc = JsonDocument.Parse(await reader.ReadToEndAsync());
                code = doc.RootElement.GetProperty("code").GetString();
                if (doc.RootElement.TryGetProperty("remember", out var r))
                    remember = r.ValueKind == JsonValueKind.True || (r.ValueKind == JsonValueKind.String && r.GetString() == "1");
            }

            var secret = SettingsRepository.Get(SettingsRepository.KeyTotpSecret);

            if (string.IsNullOrWhiteSpace(secret) || TotpService.VerifyCode(secret, code ?? ""))
            {
                LoginThrottle.Reset(ip);
                var token = AdminSessions.Create(remember, "lan");

                ctx.Response.Cookies.Append("pc_admin_session", token, new CookieOptions
                {
                    HttpOnly = true,
                    SameSite = SameSiteMode.Strict,
                    Expires = new DateTimeOffset(AdminSessions.ExpiresAt(token)!.Value)
                });

                return Results.Redirect("/admin");
            }

            LoginThrottle.RecordFailure(ip);
            return Results.Redirect("/admin?error=1");
        });

        app.MapGet("/api/admin/logout", (HttpContext ctx) =>
        {
            if (ctx.Request.Cookies.TryGetValue("pc_admin_session", out var token))
                AdminSessions.Delete(token);
            ctx.Response.Cookies.Delete("pc_admin_session");
            return Results.Redirect("/admin");
        });

        // Web Admin Dashboard JSON API
        app.MapGet("/api/admin/dashboard", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            var today = DateOnly.FromDateTime(DateTime.Now);
            var dayOfWeek = DateTime.Now.DayOfWeek;
            var users = UserRepository.GetAll().ToDictionary(u => u.Id, u => u);
            var restrictedUsers = users.Values.Where(u => u.IsRestricted).ToList();

            // Query parameters for ActivityWatch timeline
            var filterUser = ctx.Request.Query["user"].ToString();
            var filterDateStr = ctx.Request.Query["date"].ToString();
            var filterRange = ctx.Request.Query["range"].ToString(); // "day" or "week"

            var targetDate = today;
            if (!string.IsNullOrWhiteSpace(filterDateStr) && DateOnly.TryParse(filterDateStr, out var parsedDate))
            {
                targetDate = parsedDate;
            }

            var fromDate = string.Equals(filterRange, "week", StringComparison.OrdinalIgnoreCase)
                ? targetDate.AddDays(-6)
                : targetDate;

            int? targetUserId = null;
            if (!string.IsNullOrWhiteSpace(filterUser) && !string.Equals(filterUser, "all", StringComparison.OrdinalIgnoreCase))
            {
                var matched = restrictedUsers.FirstOrDefault(u => string.Equals(u.Username, filterUser, StringComparison.OrdinalIgnoreCase));
                if (matched != null) targetUserId = matched.Id;
            }

            var sessionList = new List<object>();
            foreach (var (sessionId, activeSession) in _sessionTracker.ActiveSessions)
            {
                var user = UserRepository.GetBySid(activeSession.UserSid);
                if (user == null) continue;
                var isRestricted = user.IsRestricted;
                var limit = isRestricted ? ScheduleRepository.GetEffectiveLimit(user.Id, dayOfWeek, today) : null;
                var usage = isRestricted ? UsageRepository.GetUsage(user.Id, today) : null;
                var status = ChildStatus.Compute(limit, usage); // the real allowance; the admin sees the cap as a flag
                var capped = isRestricted && limit != null && ChildAllowance.Compute(user, limit, usage).Capped;
                var (currentApp, isAppLive) = CurrentApp(activeSession.Username);

                sessionList.Add(new
                {
                    sessionId,
                    username = activeSession.Username,
                    userId = user.Id,
                    isRestricted,
                    isLocked = activeSession.IsLocked,
                    remainingMinutes = status.RemainingMinutes,
                    totalAllowed = status.TotalAllowed,
                    capped,
                    curfew = limit != null ? $"{limit.ScheduleStart:HH:mm}–{limit.ScheduleEnd:HH:mm}" : "None",
                    currentApp,
                    isAppLive
                });
            }

            var invariant = System.Globalization.CultureInfo.InvariantCulture;
            var dayEvents = EventRepository.GetEvents(from: DateTime.Now.AddHours(-24)); // newest first

            var children = restrictedUsers.OrderBy(u => u.Username, StringComparer.OrdinalIgnoreCase).Select(u =>
            {
                var limit = ScheduleRepository.GetEffectiveLimit(u.Id, dayOfWeek, today);
                var childUsage = UsageRepository.GetUsage(u.Id, today);
                var status = ChildStatus.Compute(limit, childUsage); // the real allowance; the admin sees the cap as a flag
                var capped = limit != null && ChildAllowance.Compute(u, limit, childUsage).Capped;
                var session = ChildStatus.PickSession(_sessionTracker.ActiveSessions.Values.Where(s => s.UserSid == u.Sid), s => s.IsLocked);
                var (currentApp, isAppLive) = session != null ? CurrentApp(session.Username) : ("", false);
                var lastLogout = session != null ? null : dayEvents.FirstOrDefault(e => e.UserSid == u.Sid
                    && e.EventType is EventType.LOGOUT or EventType.FORCED_LOGOUT
                    && DateOnly.FromDateTime(e.Timestamp) == today);

                return new
                {
                    userId = u.Id,
                    username = u.Username,
                    hasLimit = status.HasLimit,
                    remainingMinutes = status.RemainingMinutes,
                    usedMinutes = status.UsedMinutes,
                    totalAllowed = status.TotalAllowed,
                    capped,
                    windowStart = limit?.ScheduleStart.ToString("HH:mm", invariant),
                    windowEnd = limit?.ScheduleEnd.ToString("HH:mm", invariant),
                    session = session == null ? null : new { sessionId = session.SessionId, isLocked = session.IsLocked, currentApp, isAppLive },
                    lastSeen = lastLogout?.Timestamp.ToString("HH:mm", invariant)
                };
            }).ToList();

            var usernamesBySid = users.Values.ToDictionary(u => u.Sid, u => u.Username);
            var recentEvents = dayEvents.Take(8).Select(e => new
            {
                time = e.Timestamp.ToString("HH:mm", invariant),
                date = e.Timestamp.ToString("yyyy-MM-dd", invariant),
                username = usernamesBySid.GetValueOrDefault(e.UserSid), // null for SYSTEM events
                kind = EventFeed.Kind(e.EventType, e.Details)
            }).ToList();

            var recentRequests = GraceRequestRepository.GetRecentRequests(50)
                .Select(r => new
                {
                    r.Id,
                    userId = r.UserId,
                    username = users.TryGetValue(r.UserId, out var u) ? u.Username : $"User #{r.UserId}",
                    requestType = r.RequestType,
                    targetDate = r.TargetDate?.ToString("yyyy-MM-dd", invariant),
                    requestedStart = r.RequestedStart?.ToString("HH:mm", invariant),
                    requestedEnd = r.RequestedEnd?.ToString("HH:mm", invariant),
                    r.RequestedMinutes,
                    r.Reason,
                    r.Status,
                    createdAt = r.CreatedAt.ToString("HH:mm:ss")
                });

            // Hourly distribution for 24-hour timeline bar
            var hourlyDistribution = AppUsageRepository.GetHourlyDistribution(targetUserId, fromDate, targetDate);

            // Detailed app usage for selected user & date range
            var usageRecords = AppUsageRepository.GetUsageForRange(targetUserId, fromDate, targetDate);
            var totalMinutes = usageRecords.Sum(r => r.Minutes);

            var appUsageList = usageRecords.Select(r => new
            {
                userId = r.UserId,
                username = users.TryGetValue(r.UserId, out var u) ? u.Username : $"User #{r.UserId}",
                processName = r.ProcessName,
                windowTitle = r.WindowTitle,
                minutes = r.Minutes,
                percentage = totalMinutes > 0 ? (int)Math.Round((double)r.Minutes / totalMinutes * 100) : 0
            }).ToList();

            var availableUsers = restrictedUsers.Select(u => u.Username).ToList();
            var managedUsers = restrictedUsers.Select(u =>
            {
                var baseLim = LimitRepository.GetByUserId(u.Id);
                var customList = ScheduleRepository.GetWeeklySchedule(u.Id);
                return new
                {
                    id = u.Id,
                    username = u.Username,
                    baseMinutes = baseLim?.DailyMinutes ?? 120,
                    baseStart = baseLim != null ? baseLim.ScheduleStart.ToString("HH:mm") : "08:00",
                    baseEnd = baseLim != null ? baseLim.ScheduleEnd.ToString("HH:mm") : "22:00",
                    customCount = customList.Count
                };
            }).ToList();

            return Results.Ok(new
            {
                turn = TurnEndpoints.Board(_sessionTracker.GetConsoleUser()?.Id, DateTime.Now),
                turns = TurnEndpoints.LiveTurns(DateTime.Now),
                sessions = sessionList,
                children,
                events = recentEvents,
                requests = recentRequests,
                managedUsers,
                appUsage = appUsageList,
                hourlyTimeline = hourlyDistribution,
                totalMinutes,
                availableUsers,
                newDevices = VpsEndpoints.NewDevices(DateTime.Now),
                vpsOutage = ParentalControl.Service.Tunnel.VpsHealthMonitor.CurrentOutage(),
                selectedUser = string.IsNullOrWhiteSpace(filterUser) ? "all" : filterUser,
                selectedDate = targetDate.ToString("yyyy-MM-dd"),
                selectedRange = string.Equals(filterRange, "week", StringComparison.OrdinalIgnoreCase) ? "week" : "day"
            });
        });

        // All events of one day for the Aktivitas tab, newest first. "total" counts the whole day.
        app.MapGet("/api/admin/events", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            var invariant = System.Globalization.CultureInfo.InvariantCulture;
            var date = DateOnly.FromDateTime(DateTime.Now);
            var dateText = ctx.Request.Query["date"].ToString();
            if (dateText.Length > 0 && !DateOnly.TryParseExact(dateText, "yyyy-MM-dd", invariant, System.Globalization.DateTimeStyles.None, out date))
                return Results.BadRequest(new { error = "date must be yyyy-MM-dd" });

            var limit = int.TryParse(ctx.Request.Query["limit"], out var requested) ? Math.Clamp(requested, 1, 10000) : 100;
            var users = UserRepository.GetAll();
            var filter = ctx.Request.Query["user"].ToString();
            var everyone = filter.Length == 0 || filter == "all";
            var only = everyone ? null : users.FirstOrDefault(u => string.Equals(u.Username, filter, StringComparison.OrdinalIgnoreCase));

            // An unknown name gets an empty list, never everyone's events.
            var dayEvents = !everyone && only == null
                ? []
                : EventRepository.GetEvents(date.ToDateTime(TimeOnly.MinValue), date.ToDateTime(new TimeOnly(23, 59, 59, 999)), only?.Sid);
            var names = users.ToDictionary(u => u.Sid, u => u.Username);

            return Results.Ok(new
            {
                date = date.ToString("yyyy-MM-dd", invariant),
                total = dayEvents.Count,
                events = dayEvents.Take(limit).Select(e => new
                {
                    time = e.Timestamp.ToString("HH:mm", invariant),
                    username = names.GetValueOrDefault(e.UserSid),
                    isSystem = e.UserSid == "SYSTEM",
                    kind = EventFeed.Kind(e.EventType, e.Details),
                    details = e.Details
                })
            });
        });

        // Web Admin Grant Time API
        app.MapPost("/api/admin/grant", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            using var reader = new StreamReader(ctx.Request.Body);
            var doc = JsonDocument.Parse(await reader.ReadToEndAsync());
            var userId = doc.RootElement.GetProperty("userId").GetInt32();
            var minutes = doc.RootElement.GetProperty("minutes").GetInt32();

            if (minutes == 0) return Results.BadRequest(new { error = "minutes must not be 0" });

            // Negative minutes take time away; positive grant it (and may move today's window end).
            var result = minutes > 0
                ? BonusGrant.Grant(userId, minutes, DateTime.Now)
                : BonusGrant.Take(userId, -minutes, DateTime.Now);
            var user = UserRepository.GetAll().FirstOrDefault(u => u.Id == userId);
            if (user != null && minutes < 0)
            {
                if (result.TakenMinutes > 0)
                    EventRepository.LogEvent(user.Sid, EventType.BONUS_TAKEN, $"Web Admin took -{result.TakenMinutes}m");
            }
            else if (user != null)
            {
                EventRepository.LogEvent(user.Sid, EventType.LOGIN, $"Web Admin granted +{minutes}m bonus{result.UntilText}");
                var active = SessionManager.GetConnectedSessions().FirstOrDefault(s => s.Sid == user.Sid);
                if (active.Sid != null)
                {
                    var msg = SettingsRepository.GetMessage(SettingsRepository.KeyMsgBonusGranted, new Dictionary<string, string>
                    {
                        ["minutes"] = minutes.ToString()
                    }) + PopupText.Until(result.UntilText, PopupText.Language());
                    NotificationManager.SendMessage(active.SessionId, "Parental Control", msg, false, 15);
                }
            }

            return Results.Ok(new { success = true, scheduleEndExtendedTo = result.ScheduleEndExtendedTo?.ToString("HH:mm", System.Globalization.CultureInfo.InvariantCulture), takenMinutes = result.TakenMinutes });
        });

        // Web Admin Force Logoff API
        app.MapPost("/api/admin/force-logoff", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            using var reader = new StreamReader(ctx.Request.Body);
            var doc = JsonDocument.Parse(await reader.ReadToEndAsync());
            var sessionId = doc.RootElement.GetProperty("sessionId").GetInt32();

            NotificationManager.SendMessage(sessionId, "Parental Control", PopupText.SessionTerminated(PopupText.Language()), true, 5);
            SessionManager.ForceLogoff(sessionId);
            _sessionTracker.RemoveSession(sessionId);

            return Results.Ok(new { success = true });
        });

        // Web Admin Lock Session with Pre-Warning API
        app.MapPost("/api/admin/lock-session", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var doc = JsonDocument.Parse(await reader.ReadToEndAsync());
                var sessionId = doc.RootElement.GetProperty("sessionId").GetInt32();
                var message = doc.RootElement.TryGetProperty("message", out var mProp) ? mProp.GetString() : "";
                var seconds = LockDelay.Normalize(
                    doc.RootElement.TryGetProperty("seconds", out var sProp) && sProp.ValueKind != JsonValueKind.Null ? sProp.GetInt32() : null);

                if (string.IsNullOrWhiteSpace(message))
                {
                    message = SettingsRepository.GetMessage(SettingsRepository.KeyMsgRemoteLock);
                }

                var sessionUser = _sessionTracker.ActiveSessions.TryGetValue(sessionId, out var s) ? s.Username : $"Session {sessionId}";

                _logger.Information("Lock requested for session {SessionId} ({Username}) with {Seconds}s countdown: {Message}",
                    sessionId, sessionUser, seconds, message);

                if (seconds == 0)
                {
                    SessionManager.LockSession(sessionId);
                    _sessionTracker.OnSessionLock(sessionId, $"Remote lock from Web Admin (immediate): {message}");
                    return Results.Ok(new { success = true, message = $"Layar {sessionUser} dikunci." });
                }

                // 1. Send unskippable native Win32 popup into session with countdown duration
                var lang = PopupText.Language();
                var popupText = PopupText.LockCountdown(lang, message, seconds);
                NotificationManager.SendMessage(sessionId, PopupText.Title(PopupTitle.ScreenLocking, lang), popupText, isWarning: true, timeoutSeconds: seconds);

                // 2. Schedule lock after countdown so user has 10-15s to view/save
                _ = Task.Run(async () =>
                {
                    await Task.Delay(TimeSpan.FromSeconds(seconds));
                    SessionManager.LockSession(sessionId);
                    _sessionTracker.OnSessionLock(sessionId, $"Remote lock from Web Admin ({seconds}s delay): {message}");
                });

                return Results.Ok(new { success = true, message = $"Peringatan dikirim ke {sessionUser}. Layar akan dikunci dalam {seconds} detik." });
            }
            catch (Exception ex)
            {
                _logger.Error(ex, "Failed to execute lock session request");
                return Results.BadRequest(new { error = "Invalid lock request payload." });
            }
        });

        // Web Admin Dispatch Interactive Prompt API
        app.MapPost("/api/admin/prompt/send", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var doc = JsonDocument.Parse(await reader.ReadToEndAsync());
                var username = doc.RootElement.GetProperty("username").GetString() ?? "";
                var message = doc.RootElement.GetProperty("message").GetString() ?? "";
                var urgency = doc.RootElement.TryGetProperty("urgency", out var uProp) ? uProp.GetString() ?? "NORMAL" : "NORMAL";
                var targetDisplay = doc.RootElement.TryGetProperty("targetDisplay", out var dProp) ? dProp.GetInt32() : -1;
                var customOptions = doc.RootElement.TryGetProperty("customOptions", out var cProp) ? cProp.GetString() : null;

                if (string.IsNullOrWhiteSpace(username) || string.IsNullOrWhiteSpace(message))
                {
                    return Results.BadRequest(new { error = "Pengguna dan pesan harus diisi." });
                }

                var user = UserRepository.GetByUsername(username)
                    ?? UserRepository.GetAll().FirstOrDefault(u => u.Username.Equals(username, StringComparison.OrdinalIgnoreCase));
                if (user == null)
                {
                    return Results.NotFound(new { error = $"Pengguna '{username}' tidak ditemukan." });
                }

                var promptId = SessionPromptRepository.Create(user.Sid, user.Username, message, urgency, targetDisplay, customOptions);
                EventRepository.LogEvent(user.Sid, EventType.PROMPT_SENT, $"Pesan interaktif dikirim ke {user.Username}: \"{message}\" (Prioritas: {urgency})");

                var activeSession = SessionManager.GetConnectedSessions().FirstOrDefault(s => s.Sid == user.Sid);
                if (activeSession.Sid != null)
                {
                    _sessionTracker.EnsureAgentRunning(activeSession.SessionId);

                    if (!SessionManager.IsProcessRunningInSession("ParentalControl.Agent", activeSession.SessionId))
                    {
                        var popupTitle = PopupText.Title(urgency == "URGENT" ? PopupTitle.UrgentMessage : PopupTitle.ParentMessage, PopupText.Language());
                        NotificationManager.SendMessage(activeSession.SessionId, popupTitle, message, urgency == "URGENT", timeoutSeconds: 30);
                    }
                }

                return Results.Ok(new { success = true, promptId });
            }
            catch (Exception ex)
            {
                _logger.Error(ex, "Failed to send prompt to user");
                return Results.BadRequest(new { error = ex.Message });
            }
        });

        // Web Admin Prompt History API
        app.MapGet("/api/admin/prompts", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            return Results.Ok(SessionPromptRepository.GetHistory(20));
        });
        // Web Admin Resolve Request API
        app.MapPost("/api/admin/resolve-request", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            int requestId, minutes;
            string? action, reason, startText = null, endText = null;
            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var doc = JsonDocument.Parse(await reader.ReadToEndAsync());
                requestId = doc.RootElement.GetProperty("requestId").GetInt32();
                action = doc.RootElement.GetProperty("action").GetString();
                minutes = doc.RootElement.TryGetProperty("minutes", out var m) && m.ValueKind != JsonValueKind.Null ? m.GetInt32() : 0;
                reason = doc.RootElement.TryGetProperty("reason", out var r) ? r.GetString() : null;
                // Optional, schedule_change only: the parent's own window (partial approval).
                if (doc.RootElement.TryGetProperty("start", out var st) && st.ValueKind == JsonValueKind.String) startText = st.GetString();
                if (doc.RootElement.TryGetProperty("end", out var en) && en.ValueKind == JsonValueKind.String) endText = en.GetString();
            }
            catch (Exception ex) when (ex is JsonException or InvalidOperationException or KeyNotFoundException or FormatException)
            {
                return Results.BadRequest(new { error = "Invalid payload" });
            }

            if (action is not ("approve" or "decline")) return Results.BadRequest(new { error = "action must be approve or decline" });

            // minutes, start and end only change a schedule_change, and only when they differ from what the child asked
            // (the admin page sends the asked minutes along with every approval). Without them nothing changes.
            ScheduleOverride? scheduleOverride = null;
            if (action == "approve" && GraceRequestRepository.GetById(requestId) is { RequestType: "schedule_change" } asked)
            {
                TimeOnly? start = null, end = null;
                if (!string.IsNullOrEmpty(startText))
                {
                    if (!TimeInput.TryParse(startText, out var sv)) return Results.BadRequest(new { error = "start is not a time" });
                    start = sv;
                }
                if (!string.IsNullOrEmpty(endText))
                {
                    if (!TimeInput.TryParse(endText, out var ev)) return Results.BadRequest(new { error = "end is not a time" });
                    end = ev;
                }
                if (minutes != 0 && minutes is < 1 or > 480) return Results.BadRequest(new { error = "minutes must be 1 to 480" });
                int? overMinutes = minutes != 0 && minutes != asked.RequestedMinutes ? minutes : null;
                if (overMinutes != null || start != null || end != null)
                    scheduleOverride = new ScheduleOverride(overMinutes, start, end);
            }

            var decision = RequestDecision.Apply(requestId, action == "approve", minutes, reason, DateTime.Now, scheduleOverride: scheduleOverride);
            if (decision.Outcome == RequestOutcome.NotFound) return Results.NotFound();
            if (decision.Outcome == RequestOutcome.Invalid) return Results.BadRequest(new { error = "minutes must be 1 to 1440" });

            var req = decision.Request!;
            if (decision.Outcome == RequestOutcome.AlreadyResolved)
                return Results.Conflict(new { error = "Request already decided", status = req.Status });

            var user = UserRepository.GetAll().FirstOrDefault(u => u.Id == req.UserId);
            if (user == null) return Results.Ok(new { success = true });

            string title, popup;
            var isWarning = false;
            var timeoutSeconds = 15;
            var popupLang = PopupText.Language();
            if (decision.Outcome == RequestOutcome.Approved)
            {
                EventRepository.LogEvent(user.Sid, EventType.LOGIN, $"Web Admin approved Request #{requestId} (+{minutes}m){decision.UntilText}");
                title = "Parental Control";
                popup = SettingsRepository.GetMessage(SettingsRepository.KeyMsgBonusGranted, new Dictionary<string, string>
                {
                    ["minutes"] = minutes.ToString()
                }) + PopupText.Until(decision.UntilText, popupLang);
            }
            else if (decision.Outcome == RequestOutcome.ScheduleApproved)
            {
                var exc = ScheduleExceptionRepository.GetForDate(req.UserId, req.TargetDate ?? req.Date)!;
                EventRepository.LogEvent(user.Sid, EventType.LOGIN, $"Schedule exception approved for {exc.ExceptionDate:yyyy-MM-dd}: {exc.DailyMinutes}m ({exc.ScheduleStart:HH:mm}-{exc.ScheduleEnd:HH:mm}) (Request #{requestId})");
                title = PopupText.Title(PopupTitle.ScheduleApproved, popupLang);
                popup = PopupText.ScheduleApproved(popupLang, exc.ExceptionDate, exc.DailyMinutes, exc.ScheduleStart, exc.ScheduleEnd);
                timeoutSeconds = 20;
            }
            else
            {
                var suffix = req.DeclineReason == null ? "" : $": {req.DeclineReason}";
                EventRepository.LogEvent(user.Sid, EventType.LOGIN_DENIED, $"Web Admin declined Request #{requestId}{suffix}");
                title = PopupText.Title(PopupTitle.RequestDeclined, popupLang);
                popup = PopupText.RequestDeclined(popupLang, req.DeclineReason);
                isWarning = true;
            }

            var active = SessionManager.GetConnectedSessions().FirstOrDefault(s => s.Sid == user.Sid);
            if (active.Sid != null)
            {
                NotificationManager.SendMessage(active.SessionId, title, popup, isWarning, timeoutSeconds);
            }

            return Results.Ok(new { success = true });
        });

        // Admin Trigger Capture API (Single-shot or Watch mode)
        app.MapPost("/api/admin/capture/request", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            using var reader = new StreamReader(ctx.Request.Body);
            var body = await reader.ReadToEndAsync();
            var doc = JsonDocument.Parse(body);
            var username = doc.RootElement.GetProperty("username").GetString();
            var mode = doc.RootElement.TryGetProperty("mode", out var m) ? m.GetString() ?? "single" : "single";
            var enableWatch = doc.RootElement.TryGetProperty("enableWatch", out var ew) && ew.GetBoolean();

            if (string.IsNullOrWhiteSpace(username)) return Results.BadRequest(new { error = "Parameter 'username' harus diisi." });

            var user = UserRepository.GetByUsername(username);
            if (user == null) return Results.NotFound(new { error = "User tidak ditemukan." });

            var session = _sessionTracker.ActiveSessions.Values.FirstOrDefault(s => s.UserSid == user.Sid);
            if (session == null || session.IsLocked)
            {
                return Results.BadRequest(new { error = $"Sesi {username} sedang terkunci atau tidak aktif di desktop." });
            }

            if (mode == "watch")
            {
                var state = _captureStates.GetOrAdd(user.Username, _ => new CaptureCommandState());
                state.WatchMode = enableWatch;
                state.CaptureRequested = enableWatch;
                state.WatchExpiresAt = enableWatch ? DateTime.Now.AddMinutes(10) : DateTime.MinValue;
                state.Trigger = "WATCH";
                return Results.Ok(new { success = true, watchMode = enableWatch });
            }
            else
            {
                var state = _captureStates.GetOrAdd(user.Username, _ => new CaptureCommandState());
                state.CaptureRequested = true;
                state.Trigger = "MANUAL";
                return Results.Ok(new { success = true, captureRequested = true });
            }
        });

        // Admin Heartbeat for Watch Mode (extends timeout)
        app.MapPost("/api/admin/capture/heartbeat", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            var username = ctx.Request.Query["user"].ToString();
            if (!string.IsNullOrWhiteSpace(username) && _captureStates.TryGetValue(username, out var cs) && cs.WatchMode)
            {
                cs.WatchExpiresAt = DateTime.Now.AddMinutes(10);
            }
            return Results.Ok(new { success = true });
        });

        // Admin Get Latest Capture API
        app.MapGet("/api/admin/captures/latest", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            var username = ctx.Request.Query["user"].ToString();
            if (string.IsNullOrWhiteSpace(username) || username == "all")
            {
                var firstRestricted = UserRepository.GetAll().FirstOrDefault(u => u.IsRestricted);
                if (firstRestricted == null) return Results.Ok(new { capture = (object?)null });
                username = firstRestricted.Username;
            }

            var user = UserRepository.GetByUsername(username);
            if (user == null) return Results.NotFound();

            var latest = ScreenCaptureRepository.GetLatestByUser(user.Id);
            if (latest == null) return Results.Ok(new { capture = (object?)null });

            return Results.Ok(new
            {
                capture = new
                {
                    id = latest.Id,
                    userId = latest.UserId,
                    username = user.Username,
                    timestamp = latest.Timestamp.ToString("yyyy-MM-dd HH:mm:ss"),
                    width = latest.Width,
                    height = latest.Height,
                    fileSizeBytes = latest.FileSizeBytes,
                    triggerType = latest.TriggerType,
                    url = $"/api/admin/captures/{latest.Id}"
                }
            });
        });

        // Admin Get Recent Captures API
        app.MapGet("/api/admin/captures/recent", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            var username = ctx.Request.Query["user"].ToString();
            int.TryParse(ctx.Request.Query["limit"], out var limit);
            if (limit <= 0) limit = 10;

            if (string.IsNullOrWhiteSpace(username) || username == "all")
            {
                var firstRestricted = UserRepository.GetAll().FirstOrDefault(u => u.IsRestricted);
                if (firstRestricted == null) return Results.Ok(new { captures = Array.Empty<object>() });
                username = firstRestricted.Username;
            }

            var user = UserRepository.GetByUsername(username);
            if (user == null) return Results.NotFound();

            var recent = ScreenCaptureRepository.GetRecentByUser(user.Id, limit);
            var list = recent.Select(r => new
            {
                id = r.Id,
                userId = r.UserId,
                username = user.Username,
                timestamp = r.Timestamp.ToString("HH:mm:ss"),
                date = r.Timestamp.ToString("yyyy-MM-dd"),
                width = r.Width,
                height = r.Height,
                fileSizeBytes = r.FileSizeBytes,
                triggerType = r.TriggerType,
                url = $"/api/admin/captures/{r.Id}"
            }).ToList();

            return Results.Ok(new { captures = list });
        });

        // Admin Serve Capture JPEG Image
        app.MapGet("/api/admin/captures/{id:int}", (HttpContext ctx, int id) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            var record = ScreenCaptureRepository.GetById(id);
            if (record == null || !File.Exists(record.FilePath))
            {
                return Results.NotFound();
            }

            return Results.File(record.FilePath, "image/jpeg");
        });

        // Admin Push Capture to Telegram
        app.MapPost("/api/admin/capture/telegram", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();

            int.TryParse(ctx.Request.Query["id"], out var id);
            var record = ScreenCaptureRepository.GetById(id);
            if (record == null || !File.Exists(record.FilePath))
            {
                return Results.NotFound(new { error = "Tangkapan layar tidak ditemukan." });
            }

            var chatId = SettingsRepository.Get(SettingsRepository.KeyTelegramChatId);
            if (string.IsNullOrWhiteSpace(chatId))
            {
                return Results.BadRequest(new { error = "Telegram Chat ID belum dikonfigurasi di Settings." });
            }

            var user = UserRepository.GetAll().FirstOrDefault(u => u.Id == record.UserId);
            var photoBytes = await File.ReadAllBytesAsync(record.FilePath);
            var caption = $"📸 *Tangkapan Layar Desktop* ({user?.Username ?? "User"})\n⏰ Waktu: `{record.Timestamp:yyyy-MM-dd HH:mm:ss}`\n📏 Resolusi: {record.Width}x{record.Height}\n🏷️ Trigger: {record.TriggerType}";

            var success = await _telegramBotService.SendPhotoAsync(chatId, photoBytes, caption);
            return Results.Ok(new { success });
        });

        // Admin Schedule Management GET API
        app.MapGet("/api/admin/schedule", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            var userIdStr = ctx.Request.Query["userId"].ToString();
            if (!int.TryParse(userIdStr, out var userId))
            {
                return Results.BadRequest(new { error = "Invalid userId" });
            }

            var user = UserRepository.GetById(userId);
            if (user == null)
            {
                return Results.NotFound(new { error = "User not found" });
            }

            var baseSchedule = BaseSchedule.From(LimitRepository.GetByUserId(userId));
            var customSchedules = ScheduleRepository.GetWeeklySchedule(userId);

            var dayNames = new (DayOfWeek Day, string Name)[]
            {
                (DayOfWeek.Monday, "Senin"),
                (DayOfWeek.Tuesday, "Selasa"),
                (DayOfWeek.Wednesday, "Rabu"),
                (DayOfWeek.Thursday, "Kamis"),
                (DayOfWeek.Friday, "Jumat"),
                (DayOfWeek.Saturday, "Sabtu"),
                (DayOfWeek.Sunday, "Minggu")
            };

            var (hasLimit, baseMinutes, baseStart, baseEnd) = baseSchedule;

            var days = dayNames.Select(dn =>
            {
                var custom = customSchedules.FirstOrDefault(s => s.DayOfWeek == dn.Day);
                return new
                {
                    dayOfWeek = (int)dn.Day,
                    dayName = dn.Name,
                    isCustom = custom != null,
                    dailyMinutes = custom?.DailyMinutes ?? baseMinutes,
                    scheduleStart = custom != null ? custom.ScheduleStart.ToString("HH:mm") : baseStart,
                    scheduleEnd = custom != null ? custom.ScheduleEnd.ToString("HH:mm") : baseEnd
                };
            }).ToList();

            var today = DateOnly.FromDateTime(DateTime.Now);
            var upcomingExceptions = ScheduleExceptionRepository.GetUpcomingForUser(userId, today)
                .Select(e => new
                {
                    id = e.Id,
                    date = e.ExceptionDate.ToString("yyyy-MM-dd"),
                    dailyMinutes = e.DailyMinutes,
                    scheduleStart = e.ScheduleStart.ToString("HH:mm"),
                    scheduleEnd = e.ScheduleEnd.ToString("HH:mm")
                }).ToList();

            return Results.Ok(new
            {
                userId = user.Id,
                username = user.Username,
                hasLimit,
                baseDailyMinutes = baseMinutes,
                baseScheduleStart = baseStart,
                baseScheduleEnd = baseEnd,
                days,
                upcomingExceptions
            });
        });
        // Admin Schedule Exception Add/Upsert POST API
        app.MapPost("/api/admin/schedule-exception", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var body = await reader.ReadToEndAsync();
                var doc = JsonDocument.Parse(body);
                var root = doc.RootElement;
                var userId = root.GetProperty("userId").GetInt32();
                var dateStr = root.GetProperty("date").GetString();
                if (!DateOnly.TryParse(dateStr, out var date))
                    return Results.BadRequest(new { error = "Tanggal tidak valid." });

                var minutes = root.GetProperty("dailyMinutes").GetInt32();
                var startStr = root.GetProperty("scheduleStart").GetString() ?? "08:00";
                var endStr = root.GetProperty("scheduleEnd").GetString() ?? "22:00";
                if (!TimeInput.TryParse(startStr, out var start) || !TimeInput.TryParse(endStr, out var end) || start >= end)
                    return Results.BadRequest(new { error = "Jam batas tidak valid." });
                if (minutes < 1 || minutes > 1440)
                    return Results.BadRequest(new { error = "Menit harian harus antara 1 dan 1440." });

                ScheduleExceptionRepository.Upsert(new ScheduleException
                {
                    UserId = userId,
                    ExceptionDate = date,
                    DailyMinutes = minutes,
                    ScheduleStart = start,
                    ScheduleEnd = end,
                    CreatedAt = DateTime.Now
                });

                return Results.Ok(new { success = true });
            }
            catch (Exception ex)
            {
                return Results.BadRequest(new { error = ex.Message });
            }
        });

        // Admin Schedule Exception Delete API
        app.MapDelete("/api/admin/schedule-exception", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            var idStr = ctx.Request.Query["id"].ToString();
            if (!int.TryParse(idStr, out var id))
                return Results.BadRequest(new { error = "ID tidak valid." });

            ScheduleExceptionRepository.Delete(id);
            return Results.Ok(new { success = true });
        });


        // Admin Schedule Management POST API
        app.MapPost("/api/admin/schedule", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var body = await reader.ReadToEndAsync();
                var doc = JsonDocument.Parse(body);
                var root = doc.RootElement;

                var userId = root.GetProperty("userId").GetInt32();
                var baseMinutes = root.GetProperty("baseDailyMinutes").GetInt32();
                var baseStartStr = root.GetProperty("baseScheduleStart").GetString() ?? "08:00";
                var baseEndStr = root.GetProperty("baseScheduleEnd").GetString() ?? "22:00";

                if (!TimeInput.TryParse(baseStartStr, out var baseStart) || !TimeInput.TryParse(baseEndStr, out var baseEnd) || baseStart >= baseEnd)
                {
                    return Results.BadRequest(new { error = "Jam batas standar tidak valid (Format HH:mm, jam mulai harus lebih awal dari jam selesai)." });
                }
                if (baseMinutes < 1 || baseMinutes > 1440)
                {
                    return Results.BadRequest(new { error = "Menit harian harus antara 1 dan 1440." });
                }

                // Save base limits
                LimitRepository.Upsert(new LimitConfig
                {
                    UserId = userId,
                    DailyMinutes = baseMinutes,
                    ScheduleStart = baseStart,
                    ScheduleEnd = baseEnd
                });

                // Process 7 days
                if (root.TryGetProperty("days", out var daysElement) && daysElement.ValueKind == JsonValueKind.Array)
                {
                    foreach (var d in daysElement.EnumerateArray())
                    {
                        var dayOfWeek = (DayOfWeek)d.GetProperty("dayOfWeek").GetInt32();
                        var isCustom = d.GetProperty("isCustom").GetBoolean();
                        if (isCustom)
                        {
                            var dMinutes = d.GetProperty("dailyMinutes").GetInt32();
                            var dStartStr = d.GetProperty("scheduleStart").GetString() ?? "08:00";
                            var dEndStr = d.GetProperty("scheduleEnd").GetString() ?? "22:00";
                            if (TimeInput.TryParse(dStartStr, out var dStart) && TimeInput.TryParse(dEndStr, out var dEnd) && dStart < dEnd)
                            {
                                ScheduleRepository.SaveDaySchedule(new DaySchedule
                                {
                                    UserId = userId,
                                    DayOfWeek = dayOfWeek,
                                    DailyMinutes = Math.Clamp(dMinutes, 1, 1440),
                                    ScheduleStart = dStart,
                                    ScheduleEnd = dEnd
                                });
                            }
                        }
                        else
                        {
                            ScheduleRepository.DeleteDaySchedule(userId, dayOfWeek);
                        }
                    }
                }

                return Results.Ok(new { success = true, message = "Jadwal berhasil disimpan." });
            }
            catch (Exception ex)
            {
                return Results.BadRequest(new { error = ex.Message });
            }
        });

        // Admin Check Updates API
        app.MapGet("/api/admin/update/check", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            var res = await UpdateService.CheckForUpdatesAsync();
            return Results.Ok(new
            {
                currentVersion = AppVersion.DisplayName,
                latestVersion = res.LatestVersion,
                hasUpdate = res.HasUpdate,
                releaseTitle = res.ReleaseTitle,
                releaseNotes = res.ReleaseNotes,
                downloadUrl = res.DownloadUrl,
                error = res.Error
            });
        });

        // Admin Apply Update API
        app.MapPost("/api/admin/update/apply", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            using var reader = new StreamReader(ctx.Request.Body);
            var body = await reader.ReadToEndAsync();
            var doc = JsonDocument.Parse(body);
            var downloadUrl = doc.RootElement.GetProperty("downloadUrl").GetString();
            if (string.IsNullOrWhiteSpace(downloadUrl))
            {
                return Results.BadRequest(new { error = "Download URL required." });
            }

            var (success, msg) = await UpdateService.DownloadAndApplyUpdateAsync(downloadUrl);
            return Results.Ok(new { success, message = msg });
        });

        // Admin Settings GET API
        app.MapGet("/api/admin/settings", (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            var children = UserRepository.GetAll().Where(u => u.IsRestricted).ToList();
            var dayoff = SettingsInput.GetDayoffTemplate();
            return Results.Ok(new
            {
                telegramConfigured = !string.IsNullOrWhiteSpace(SettingsRepository.Get(SettingsRepository.KeyTelegramBotToken)) &&
                                     !string.IsNullOrWhiteSpace(SettingsRepository.Get(SettingsRepository.KeyTelegramChatId)),
                telegramNotifySignIn = SettingsRepository.IsTelegramNotifySignInEnabled(),
                telegramNotifySignOut = SettingsRepository.IsTelegramNotifySignOutEnabled(),
                telegramNotifyAdminLogon = SettingsRepository.IsTelegramNotifyAdminLogonEnabled(),
                promptResponsePresets = SettingsRepository.Get(SettingsRepository.KeyPromptResponsePresets, SettingsRepository.DefaultPromptResponsePresets),
                languagePreset = SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"),
                alertIntervals = SettingsRepository.Get(SettingsRepository.KeyAlertIntervals, "15,5,1"),
                maxDailyRequests = SettingsRepository.GetMaxDailyRequests(),
                turnWrapUpMinutes = SettingsRepository.GetTurnWrapUpMinutes(),
                messages = SettingsInput.MessageNames.ToDictionary(m => m.Key, m => SettingsRepository.GetMessage(m.Value)),
                messageDefaults = ChildMessageDefaults(),
                linkModes = children.ToDictionary(u => u.Sid, u => SettingsRepository.GetLinkMode(u.Sid).ToString().ToLowerInvariant()),
                linkChildren = children.Select(u => new
                {
                    sid = u.Sid,
                    username = u.Username,
                    mode = SettingsRepository.GetLinkMode(u.Sid).ToString().ToLowerInvariant()
                }),
                linkFreeMinutes = SettingsRepository.GetLinkFreeMinutes(),
                linkCoverIdleMinutes = SettingsRepository.GetLinkCoverIdleMinutes(),
                chatEnabled = SettingsRepository.Get("chat_enabled", "true") == "true",
                // The VPS pages (chat, link, sign-in) default to the admin's language unless a visitor picked one.
                language = SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id") == "en" ? "en" : "id",
                adminName = SettingsRepository.GetAdminName("Admin"),
                dayoffTemplate = new { minutes = dayoff.Minutes, start = dayoff.Start, end = dayoff.End },
                vpsAlertMinutes = SettingsInput.GetVpsAlertMinutes(),
                viaVps = ctx.TunnelIdentity() is { Role: "admin" }
            });
        });

        // Admin Settings POST API
        app.MapPost("/api/admin/settings", async (HttpContext ctx) =>
        {
            if (!CheckAuth(ctx)) return Results.Unauthorized();
            try
            {
                using var reader = new StreamReader(ctx.Request.Body);
                var body = await reader.ReadToEndAsync();
                var doc = JsonDocument.Parse(body);

                if (!SettingsInput.TryApply(doc.RootElement, out var error))
                {
                    return Results.BadRequest(new { error });
                }

                if ((doc.RootElement.TryGetProperty("chatEnabled", out _) || doc.RootElement.TryGetProperty("dayoffTemplate", out _)
                     || doc.RootElement.TryGetProperty("languagePreset", out _) || doc.RootElement.TryGetProperty("adminName", out _))
                    && TunnelWorker.Current is { Connected: true } rpc)
                {
                    _ = ForwardChatSettingsAsync(rpc);
                }

                return Results.Ok(new { success = true });
            }
            catch
            {
                return Results.BadRequest(new { error = "Invalid payload" });
            }
        });

        app.MapScheduleEndpoints(CheckAuth);
        app.MapAppUsageEndpoints(CheckAuth);
        app.MapTurnEndpoints(CheckAuth, _sessionTracker, _telegramBotService, _logger);
        app.MapVpsEndpoints(CheckAuth);
        app.MapLinkEndpoints();
        app.MapPcSessionEndpoints();

        _logger.Information("Starting embedded WebServer on http://0.0.0.0:{Port}", port);
        await app.RunAsync(stoppingToken);
    }

    /// <summary>Sends chat_enabled, the language preset, the admin's name and the day-off template to the VPS: after a save, and on every tunnel welcome (a redeployed or
    /// offline VPS would otherwise keep a stale copy). Best effort.</summary>
    public static async Task ForwardChatSettingsAsync(ITunnelRpc rpc)
    {
        try
        {
            var dayoff = SettingsInput.GetDayoffTemplate();
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(5));
            await rpc.CallAsync("fam.settings.set", new
            {
                chatEnabled = SettingsRepository.Get("chat_enabled", "true") == "true",
                // The VPS pages (chat, link, sign-in) default to the admin's language unless a visitor picked one.
                language = SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id") == "en" ? "en" : "id",
                adminName = SettingsRepository.GetAdminName("Admin"),
                dayoffTemplate = new { minutes = dayoff.Minutes, start = dayoff.Start, end = dayoff.End }
            }, cts.Token);
        }
        catch
        {
            // Best-effort RPC forward; local settings are already persisted.
        }
    }

    private static Dictionary<string, string> ChildMessageDefaults()
    {
        var defaults = SettingsRepository.DefaultMessages(SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"));
        return SettingsInput.MessageNames.ToDictionary(m => m.Key, m => defaults[m.Value]);
    }

    /// <summary>The app the session agent reported in the last two minutes.</summary>
    private (string App, bool IsLive) CurrentApp(string username)
    {
        if (!_liveActivities.TryGetValue(username, out var live) || DateTime.Now - live.LastSeen >= TimeSpan.FromMinutes(2))
            return ("Inactive / Idle", false);

        return (string.IsNullOrWhiteSpace(live.WindowTitle) ? live.ProcessName : $"{live.ProcessName} — {live.WindowTitle}", true);
    }

    private bool CheckAuth(HttpContext ctx)
    {
        // Through the tunnel only the VPS-vouched admin counts; "TOTP off, everyone in" is for the home network.
        if (ctx.TunnelIdentity() is { } tunnelled) return tunnelled.Role == "admin";

        var isTotpEnabled = SettingsRepository.Get(SettingsRepository.KeyTotpEnabled, "false") == "true";
        if (!isTotpEnabled) return true;
        return IsAdminAuthenticated(ctx);
    }

    private bool IsAdminAuthenticated(HttpContext ctx) =>
        ctx.TunnelIdentity() is { } tunnelled ? tunnelled.Role == "admin" :
        ctx.Request.Cookies.TryGetValue("pc_admin_session", out var token) && AdminSessions.IsValid(token);

    private async Task<ScreenCaptureRecord?> TriggerCaptureAndWaitAsync(string username, string trigger, int timeoutSeconds = 15)
    {
        var user = UserRepository.GetByUsername(username);
        if (user == null) return null;

        var session = _sessionTracker.ActiveSessions.Values.FirstOrDefault(s => s.UserSid == user.Sid);
        if (session == null || session.IsLocked) return null;

        var tcs = new TaskCompletionSource<ScreenCaptureRecord>(TaskCreationOptions.RunContinuationsAsynchronously);
        void Handler(ScreenCaptureRecord record)
        {
            if (record.UserId == user.Id)
            {
                tcs.TrySetResult(record);
            }
        }

        OnCaptureReceived += Handler;
        try
        {
            var state = _captureStates.GetOrAdd(user.Username, _ => new CaptureCommandState());
            state.CaptureRequested = true;
            state.Trigger = trigger;

            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(timeoutSeconds));
            cts.Token.Register(() => tcs.TrySetCanceled());

            return await tcs.Task;
        }
        catch
        {
            return null;
        }
        finally
        {
            OnCaptureReceived -= Handler;
        }
    }

public sealed class CaptureCommandState
{
    public bool CaptureRequested { get; set; }
    public bool WatchMode { get; set; }
    public DateTime WatchExpiresAt { get; set; }
    public string Trigger { get; set; } = "MANUAL";
}
}
