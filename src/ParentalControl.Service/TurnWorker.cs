using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Core.Services;
using ParentalControl.Core.Turns;

namespace ParentalControl.Service;

/// <summary>Moves turn requests forward every 5 seconds and does what they ask: warn, lock, tell the parent.</summary>
public sealed class TurnWorker : BackgroundService
{
    private static readonly TimeSpan TickInterval = TimeSpan.FromSeconds(5);

    private readonly SessionTracker _sessionTracker;
    private readonly TelegramBotService _telegram;
    private readonly Serilog.ILogger _logger;

    public TurnWorker(SessionTracker sessionTracker, TelegramBotService telegram, Serilog.ILogger logger)
    {
        _sessionTracker = sessionTracker;
        _telegram = telegram;
        _logger = logger;
    }

    // The three calls into Windows, replaceable so the worker can be driven with made-up sessions.
    public Func<List<(int SessionId, string Username, string? Sid, bool IsLocked, bool Disconnected)>> SignedInSessions { get; init; } =
        SessionManager.GetSignedInSessions;
    public Func<int, bool> LockSession { get; init; } = SessionManager.LockSession;
    public Action<int, string, string> Warn { get; init; } = (sessionId, title, message) =>
        NotificationManager.SendMessage(sessionId, title, message, isWarning: true, timeoutSeconds: 30);

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        _logger.Information("Turn worker started");
        using var timer = new PeriodicTimer(TickInterval);
        while (await timer.WaitForNextTickAsync(stoppingToken))
        {
            // Asleep, "nobody is using the PC" would pass the turn.
            if (!_sessionTracker.IsAwake) continue;

            try
            {
                Tick(DateTime.Now);
            }
            catch (Exception ex)
            {
                _logger.Error(ex, "Error during turn tick");
            }
        }
    }

    public void Tick(DateTime now)
    {
        var notYetPassed = TurnRequestRepository.GetLive()
            .Where(r => r.Status != TurnStatus.HANDOVER).Select(r => r.Id).ToList();

        foreach (var effect in TurnService.Tick(_sessionTracker.GetConsoleUser()?.Id, now))
        {
            var holder = UserRepository.GetById(effect.Request.HolderId);
            var requester = UserRepository.GetById(effect.Request.RequesterId);
            if (holder == null || requester == null) continue;

            switch (effect.Kind)
            {
                case TurnEffectKind.LockHolder when holder.IsRestricted:
                    // Signed in and not yet disconnected: a Win+L locked session goes to the sign-in screen too.
                    foreach (var session in SignedInSessions().Where(s => s.Sid == holder.Sid && !s.Disconnected))
                    {
                        LockSession(session.SessionId);
                        _sessionTracker.OnSessionLock(session.SessionId, $"Turn passed to {requester.Username}");
                    }
                    break;

                case TurnEffectKind.WarnHolder:
                    // Only a screen that can show it now.
                    foreach (var session in SessionManager.Unlocked(SignedInSessions()).Where(s => s.Sid == holder.Sid))
                    {
                        var lang = PopupText.Language();
                        Warn(session.SessionId, PopupText.Title(PopupTitle.TurnEnding, lang),
                            PopupText.TurnWarning(lang, requester.Username));
                    }
                    break;

                case TurnEffectKind.Escalated:
                    EventRepository.LogEvent(requester.Sid, EventType.TURN_ESCALATED,
                        $"Turn request #{effect.Request.Id} waits for a parent ({holder.Username}: {effect.Request.EscalationReason})");
                    _ = _telegram.SendTurnEscalationAsync(effect.Request.Id);
                    _ = Chat.ChatBridge.UpsertCard(effect.Request);
                    break;
            }
        }

        // Logged here, not on LockHolder: a holder who leaves early passes the turn without one.
        foreach (var id in notYetPassed)
        {
            if (TurnRequestRepository.GetById(id) is not { Status: TurnStatus.HANDOVER } row) continue;
            if (UserRepository.GetById(row.HolderId) is not { } holder) continue;
            var requester = UserRepository.GetById(row.RequesterId)?.Username;
            EventRepository.LogEvent(holder.Sid, EventType.TURN_PASSED, $"Turn passed to {requester}");
            _logger.Information("Turn passed from {Holder} to {Requester}", holder.Username, requester);
        }
    }
}
