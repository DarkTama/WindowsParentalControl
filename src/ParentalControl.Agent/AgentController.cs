using System.Net.Http;
using System.Diagnostics;
using System.Drawing;
using System.Net.Http.Json;
using System.Windows.Threading;
using ParentalControl.Core;
using ParentalControl.Shared;

namespace ParentalControl.Agent;

public sealed record ActivePromptDto(
    int id,
    string message,
    string urgency,
    int targetDisplay,
    int timeoutSeconds,
    List<string>? options);

/// <summary>The holder's open turn request: ASKING, or COUNTDOWN to the lock.</summary>
public sealed record TurnDto(
    int id,
    string status,
    string requester,
    bool forced,
    int answerSeconds,
    int lockSeconds);

/// <summary>Whose turn it is and who is next. Sent when there are two or more children.</summary>
public sealed record TurnBoardDto(string? now, string? next, string? nextAt);

/// <summary>The <c>link</c> block of the status: the mandatory phone link. Names are the wire names.</summary>
public sealed record LinkDto(
    string mode,
    string state,
    int freeMinutes,
    int usedMinutes,
    int coverIdleMinutes,
    int reopenMinutes,
    bool linked = false,
    bool snoozed = false,
    bool connected = false,
    int? coverSecondsLeft = null);

public sealed record AgentStatusResponse(
    string? username,
    bool isRestricted,
    int remainingSeconds,
    string? curfew,
    bool isLocked,
    bool captureRequested = false,
    int watchIntervalSeconds = 0,
    bool isCurfewClamped = false,
    int? lastDeclinedId = null,
    string? lastDeclinedReason = null,
    DateTime? lastDeclinedTime = null,
    ActivePromptDto? activePrompt = null,
    string? language = null,
    TurnDto? turn = null,
    TurnBoardDto? turnBoard = null,
    bool vpsConnected = false,
    LinkDto? link = null);

/// <summary>Seconds since the last keyboard or mouse input of this session.</summary>
internal static class InputIdle
{
    [System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)]
    private struct LastInputInfo { public uint cbSize; public uint dwTime; }

    [System.Runtime.InteropServices.DllImport("user32.dll")]
    private static extern bool GetLastInputInfo(ref LastInputInfo info);

    public static int Seconds()
    {
        var info = new LastInputInfo { cbSize = (uint)System.Runtime.InteropServices.Marshal.SizeOf<LastInputInfo>() };
        return GetLastInputInfo(ref info) ? (int)Math.Max(0, (uint)Environment.TickCount - info.dwTime) / 1000 : 0;
    }
}

/// <summary>Where the service listens. Same port rule as the web host.</summary>
internal static class ServiceUrl
{
    private static readonly int Port = WebAddress.Port(Environment.GetEnvironmentVariable("PARENTAL_CONTROL_WEB_PORT"));

    public static string Api(string path) => $"http://127.0.0.1:{Port}/api/agent/{path}";

    public static void OpenRequestPage()
    {
        try
        {
            var username = Uri.EscapeDataString(Environment.UserName);
            Process.Start(new ProcessStartInfo($"http://localhost:{Port}/request?user={username}") { UseShellExecute = true });
        }
        catch { }
    }
}

public sealed class AgentController : IDisposable
{
    private readonly System.Windows.Application _app;
    private readonly System.Windows.Forms.NotifyIcon _notifyIcon;
    private readonly DispatcherTimer _statusTimer;
    private readonly DispatcherTimer _activityTimer;
    private readonly HttpClient _httpClient = new() { Timeout = TimeSpan.FromSeconds(3) };
    private readonly WidgetWindow _widgetWindow;
    private DispatcherTimer? _watchTimer;
    private int _currentWatchInterval;
    private bool _disposed;
    private int? _lastShownDeclinedId;
    private int? _lastHandledPromptId;
    private PromptDialogWindow? _activePromptDialog;
    private (int Id, string Status)? _shownTurn;
    private TurnDialogWindow? _turnDialog;
    private LinkWindow? _linkWindow;
    private LinkCoverWindow? _coverWindow;
    private readonly DispatcherTimer _linkScreenTimer;
    private DateTime? _linkClosedAt;
    private DateOnly _remindShownOn = DateOnly.MinValue;
    private bool _vpsConnected;
    private System.Windows.Forms.ToolStripMenuItem? _linkItem;

    public AgentController(System.Windows.Application app)
    {
        _app = app;
        _widgetWindow = new WidgetWindow();

        _notifyIcon = new System.Windows.Forms.NotifyIcon
        {
            Icon = SystemIcons.Shield,
            Visible = true,
            Text = L.T("agent.tray.name")
        };

        BuildContextMenu();

        // 1. Status Polling Timer (every 5 seconds)
        _statusTimer = new DispatcherTimer
        {
            Interval = TimeSpan.FromSeconds(5)
        };
        _statusTimer.Tick += async (s, e) => await PollStatusAsync();
        _statusTimer.Start();

        // 2. Foreground Activity Reporting Timer (every 20 seconds)
        _activityTimer = new DispatcherTimer
        {
            Interval = TimeSpan.FromSeconds(20)
        };
        _activityTimer.Tick += async (s, e) => await ActivityTracker.ReportActivityAsync(Environment.UserName);
        _activityTimer.Start();

        // 3. Link screen heartbeat: while the link window or cover is in front, the service does not charge usage.
        _linkScreenTimer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(15) };
        _linkScreenTimer.Tick += async (s, e) => await ReportLinkScreenAsync();
        _linkScreenTimer.Start();

        // Initial immediate poll
        _ = PollStatusAsync();
    }

    private void BuildContextMenu()
    {
        var menu = new System.Windows.Forms.ContextMenuStrip();

        var titleItem = new System.Windows.Forms.ToolStripMenuItem(L.T("agent.tray.user", Environment.UserName))
        {
            Enabled = false
        };
        menu.Items.Add(titleItem);

        var toggleWidgetItem = new System.Windows.Forms.ToolStripMenuItem(L.T("agent.tray.toggle"), null, (s, e) =>
        {
            if (_widgetWindow.Visibility == System.Windows.Visibility.Visible)
            {
                _widgetWindow.Hide();
            }
            else
            {
                _widgetWindow.Show();
                _widgetWindow.Activate();
            }
        });
        menu.Items.Add(toggleWidgetItem);
        var settingsItem = new System.Windows.Forms.ToolStripMenuItem(L.T("agent.tray.settings"), null, (s, e) =>
        {
            _widgetWindow.Dispatcher.Invoke(() => _widgetWindow.OpenSettings());
        });
        menu.Items.Add(settingsItem);

        var requestItem = new System.Windows.Forms.ToolStripMenuItem(L.T("agent.tray.request"), null,
            (s, e) => ServiceUrl.OpenRequestPage());
        menu.Items.Add(requestItem);

        // Hidden while the PC has no tunnel to the VPS: a code made then could not be read by any phone.
        _linkItem = new System.Windows.Forms.ToolStripMenuItem(L.T("agent.tray.link"), null, (s, e) => OpenLinkWindow())
        {
            Visible = _vpsConnected
        };
        menu.Items.Add(_linkItem);

        BuildWidgetMenu();

        var previous = _notifyIcon.ContextMenuStrip;
        _notifyIcon.ContextMenuStrip = menu;
        previous?.Dispose();
    }

    private void SetVpsConnected(bool connected)
    {
        if (connected == _vpsConnected) return;
        _vpsConnected = connected;
        if (_linkItem != null) _linkItem.Visible = connected;
        BuildWidgetMenu();
    }

    /// <summary>Right-click on the widget: "Hubungkan HP", only while the VPS is connected.</summary>
    private void BuildWidgetMenu()
    {
        if (!_vpsConnected)
        {
            _widgetWindow.ContextMenu = null;
            return;
        }

        var item = new System.Windows.Controls.MenuItem { Header = L.T("agent.tray.link"), MinHeight = 40 };
        item.SetResourceReference(System.Windows.Controls.Control.ForegroundProperty, "--fg-strong");
        item.Click += (_, _) => OpenLinkWindow();
        var menu = new System.Windows.Controls.ContextMenu();
        menu.SetResourceReference(System.Windows.Controls.Control.BackgroundProperty, "--surface");
        menu.SetResourceReference(System.Windows.Controls.Control.BorderBrushProperty, "--line");
        menu.Items.Add(item);
        _widgetWindow.ContextMenu = menu;
    }

    /// <summary>Opens the "Hubungkan HP" window, or brings the open one forward.</summary>
    public void OpenLinkWindow() => OpenLinkWindow(LinkWindowMode.Manual);

    private void OpenLinkWindow(LinkWindowMode mode)
    {
        _app.Dispatcher.Invoke(() =>
        {
            if (_linkWindow != null)
            {
                _linkWindow.Activate();
                return;
            }
            _linkWindow = new LinkWindow(LinkApi.ForService(_httpClient), mode, () => _ = SnoozeLinkAsync());
            _linkWindow.Closed += (_, _) => { _linkWindow = null; _linkClosedAt = DateTime.Now; };
            _linkWindow.Show();
        });
    }

    private async Task SnoozeLinkAsync()
    {
        try { await _httpClient.PostAsync(ServiceUrl.Api("link/snooze"), null); }
        catch { }
    }

    /// <summary>
    /// Opens the link window by itself: Remind once a day unless "Nanti" was chosen, Required at the first poll after
    /// sign-in and again every <c>reopenMinutes</c> after it was closed. The cover replaces it when the free time is used up.
    /// </summary>
    private void ApplyLink(LinkDto? link)
    {
        _app.Dispatcher.Invoke(() =>
        {
            if (link is { state: "cover" })
            {
                _linkWindow?.Close();
                if (_coverWindow == null)
                {
                    _coverWindow = new LinkCoverWindow(LinkApi.ForService(_httpClient), LogOffNow);
                    _coverWindow.Closed += (_, _) => _coverWindow = null;
                    _coverWindow.GoFullScreen();
                    _coverWindow.Show();
                }
                _coverWindow.SetLogoffSeconds(link.coverSecondsLeft);
                return;
            }
            _coverWindow?.CloseCover();

            if (link == null || link.mode == "off" || link.linked || !link.connected || !_vpsConnected || _linkWindow != null) return;
            if (link.mode == "remind")
            {
                var today = DateOnly.FromDateTime(DateTime.Now);
                if (link.snoozed || _remindShownOn == today) return;
                _remindShownOn = today;
                OpenLinkWindow(LinkWindowMode.Remind);
            }
            else if (_linkClosedAt == null || DateTime.Now - _linkClosedAt >= TimeSpan.FromMinutes(Math.Max(1, link.reopenMinutes)))
            {
                OpenLinkWindow(LinkWindowMode.Required);
            }
        });
    }

    private static void LogOffNow()
    {
        try { Process.Start(new ProcessStartInfo("shutdown", "/l") { UseShellExecute = false, CreateNoWindow = true }); }
        catch { }
    }

    private async Task ReportLinkScreenAsync()
    {
        try
        {
            var front = _app.Dispatcher.Invoke(() => (_linkWindow?.IsActive ?? false) || (_coverWindow?.IsActive ?? false));
            if (!front) return;
            await _httpClient.PostAsJsonAsync(ServiceUrl.Api("link/screen"), new { open = true, idleSeconds = InputIdle.Seconds() });
        }
        catch { }
    }

    /// <summary>Follows the child language set on the web. A missing or unknown value changes nothing.</summary>
    private void ApplyLanguage(string? language)
    {
        if (language is not ("id" or "en") || language == L.Lang) return;

        L.Load(_app, language);
        (UiPreferences.Load() with { Language = language }).Save();
        BuildContextMenu();
    }

    private async Task PollStatusAsync()
    {
        try
        {
            var username = Uri.EscapeDataString(Environment.UserName);
            var status = await _httpClient.GetFromJsonAsync<AgentStatusResponse>(
                ServiceUrl.Api($"status?user={username}"));

            if (status == null) return;

            ApplyLanguage(status.language);
            SetVpsConnected(status.vpsConnected);
            ApplyLink(status.link);

            // Check for interactive prompt from parent/admin (all accounts)
            if (status.activePrompt != null && status.activePrompt.id != _lastHandledPromptId)
            {
                _lastHandledPromptId = status.activePrompt.id;
                var prompt = status.activePrompt;

                _app.Dispatcher.Invoke(() =>
                {
                    _activePromptDialog?.Close();
                    _activePromptDialog = new PromptDialogWindow(
                        prompt.id,
                        prompt.message,
                        prompt.urgency,
                        prompt.targetDisplay,
                        prompt.timeoutSeconds,
                        prompt.options,
                        async (resp, reason, elapsed) =>
                        {
                            try
                            {
                                var payload = new
                                {
                                    promptId = prompt.id,
                                    response = resp,
                                    reason,
                                    turnaroundSeconds = elapsed
                                };
                                await _httpClient.PostAsJsonAsync(ServiceUrl.Api("prompt/respond"), payload);
                            }
                            catch { }
                        });
                    _activePromptDialog.Show();
                });
            }

            ApplyTurn(status.turn);

            if (!status.isRestricted)
            {
                if (_widgetWindow.Visibility == System.Windows.Visibility.Visible)
                {
                    _widgetWindow.Hide();
                }
                _notifyIcon.Text = L.T("agent.tray.unrestricted");
                return;
            }

            // User is restricted: show widget if not shown
            if (_widgetWindow.Visibility != System.Windows.Visibility.Visible)
            {
                _widgetWindow.Show();
            }

            _widgetWindow.UpdateData(
                status.remainingSeconds,
                status.curfew ?? "",
                status.isLocked,
                status.username ?? Environment.UserName,
                status.isCurfewClamped);
            _widgetWindow.UpdateBoard(status.turnBoard);

            if (status.lastDeclinedId != null && status.lastDeclinedId != _lastShownDeclinedId)
            {
                _lastShownDeclinedId = status.lastDeclinedId;
                _widgetWindow.ShowDeclineToast(
                    status.lastDeclinedReason ?? "",
                    status.lastDeclinedTime ?? DateTime.Now);
            }

            // Update NotifyIcon tooltip
            string tooltip;
            if (status.isLocked)
            {
                tooltip = L.T("agent.tray.locked");
            }
            else
            {
                var hours = status.remainingSeconds / 3600;
                var mins = (status.remainingSeconds % 3600) / 60;
                tooltip = hours > 0 ? L.T("agent.tray.left_hm", hours, mins) : L.T("agent.tray.left_m", mins);
            }

            if (tooltip.Length > 63) tooltip = tooltip.Substring(0, 63);
            _notifyIcon.Text = tooltip;
            // Check for capture command from service
            if (status.captureRequested)
            {
                _ = CaptureAndUploadAsync("MANUAL");
            }

            // Manage Watch Mode timer
            if (status.watchIntervalSeconds > 0)
            {
                if (_watchTimer == null || _currentWatchInterval != status.watchIntervalSeconds)
                {
                    _watchTimer?.Stop();
                    _currentWatchInterval = status.watchIntervalSeconds;
                    _watchTimer = new DispatcherTimer
                    {
                        Interval = TimeSpan.FromSeconds(_currentWatchInterval)
                    };
                    _watchTimer.Tick += async (s, e) => await CaptureAndUploadAsync("WATCH");
                    _watchTimer.Start();
                }
            }
            else if (_watchTimer != null)
            {
                _watchTimer.Stop();
                _watchTimer = null;
                _currentWatchInterval = 0;
            }
        }
        catch
        {
            // If service temporarily down or restarting, do not crash or block
        }
    }

    /// <summary>One popup per request and state. A countdown the holder agreed to needs none.</summary>
    private void ApplyTurn(TurnDto? turn)
    {
        (int, string)? key = turn == null ? null : (turn.id, turn.status);
        if (key == _shownTurn) return;

        _app.Dispatcher.Invoke(() =>
        {
            _turnDialog?.Close();
            _turnDialog = null;
            _shownTurn = key;
            if (turn == null || !(turn.status == "ASKING" || turn is { status: "COUNTDOWN", forced: true })) return;

            _turnDialog = new TurnDialogWindow(turn, answer => _ = SendTurnAnswerAsync(turn.id, answer));
            _turnDialog.Show();
        });
    }

    private async Task SendTurnAnswerAsync(int requestId, string answer)
    {
        try
        {
            var response = await _httpClient.PostAsJsonAsync(ServiceUrl.Api("turn/respond"),
                new { username = Environment.UserName, requestId, answer });
            // 409: the request moved on, so there is nothing left to answer.
            if (response.IsSuccessStatusCode || response.StatusCode == System.Net.HttpStatusCode.Conflict) return;
        }
        catch { }

        // The answer did not arrive: the next poll asks again.
        if (_shownTurn?.Id == requestId) _shownTurn = null;
    }

    private async Task CaptureAndUploadAsync(string trigger)
    {
        try
        {
            var bytes = ScreenCaptureHelper.CaptureScreenJpeg(1920, 70L, out var width, out var height);
            if (bytes == null || bytes.Length == 0) return;

            using var content = new ByteArrayContent(bytes);
            content.Headers.ContentType = new System.Net.Http.Headers.MediaTypeHeaderValue("image/jpeg");
            content.Headers.Add("X-User", Environment.UserName);
            content.Headers.Add("X-Trigger", trigger);
            content.Headers.Add("X-Width", width.ToString());
            content.Headers.Add("X-Height", height.ToString());

            await _httpClient.PostAsync(ServiceUrl.Api("capture"), content);
        }
        catch
        {
            // Silent capture failure; do not alert or disturb restricted user
        }
    }

    public void Dispose()
    {
        if (_disposed) return;
        _disposed = true;

        _linkWindow?.Close();
        _coverWindow?.CloseCover();
        _linkScreenTimer.Stop();
        _statusTimer?.Stop();
        _activityTimer?.Stop();
        _watchTimer?.Stop();
        _notifyIcon.Visible = false;
        _notifyIcon.Dispose();
        _httpClient.Dispose();
        try
        {
            _widgetWindow?.Close();
        }
        catch { }
    }
}
