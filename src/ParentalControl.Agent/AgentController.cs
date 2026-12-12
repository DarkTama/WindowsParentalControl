using System.Net.Http;
using System.Diagnostics;
using System.Drawing;
using System.IO;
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
    LinkDto? link = null,
    string? adminName = null);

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
            Process.Start(new ProcessStartInfo($"http://localhost:{Port}/request") { UseShellExecute = true });
        }
        catch { }
    }

    public static Task<ChatOpenOutcome> OpenChat(HttpClient http, string to) =>
        ChatSessionLaunch.OpenAsync(http, Api("chat/open"), to);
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
    private int _unreadCount;
    private Icon? _unreadTrayIcon;
    private System.Windows.Forms.ToolStripMenuItem? _linkItem;
    private System.Windows.Forms.ToolStripMenuItem? _chatItem;

    private sealed record UnreadResponse(int count);

    [System.Runtime.InteropServices.DllImport("user32.dll", SetLastError = true)]
    private static extern bool DestroyIcon(IntPtr hIcon);

    public AgentController(System.Windows.Application app)
    {
        _app = app;
        _widgetWindow = new WidgetWindow
        {
            OnOpenRequest = OpenRequest,
            OnOpenChat = () => _ = OpenChatAsync("chat")
        };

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

        _chatItem = new System.Windows.Forms.ToolStripMenuItem(FormatChatMenuText(_unreadCount), null,
            (s, e) => _ = OpenChatAsync("chat"));
        menu.Items.Add(_chatItem);

        var requestItem = new System.Windows.Forms.ToolStripMenuItem(L.T("agent.tray.request"), null,
            (s, e) => OpenRequest());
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
        if (!connected) ApplyUnread(0);
        BuildWidgetMenu();
    }

    /// <summary>Right-click on the widget: chat, request, and "Hubungkan HP" while the VPS is connected.</summary>
    private void BuildWidgetMenu()
    {
        var menu = new System.Windows.Controls.ContextMenu();
        menu.SetResourceReference(System.Windows.Controls.Control.BackgroundProperty, "--surface");
        menu.SetResourceReference(System.Windows.Controls.Control.BorderBrushProperty, "--line");

        var chatItem = new System.Windows.Controls.MenuItem { Header = FormatChatMenuText(_unreadCount), MinHeight = 40 };
        chatItem.SetResourceReference(System.Windows.Controls.Control.ForegroundProperty, "--fg-strong");
        chatItem.Click += (_, _) => _ = OpenChatAsync("chat");
        menu.Items.Add(chatItem);

        var requestItem = new System.Windows.Controls.MenuItem { Header = L.T("agent.tray.request"), MinHeight = 40 };
        requestItem.SetResourceReference(System.Windows.Controls.Control.ForegroundProperty, "--fg-strong");
        requestItem.Click += (_, _) => OpenRequest();
        menu.Items.Add(requestItem);

        if (_vpsConnected)
        {
            var linkItem = new System.Windows.Controls.MenuItem { Header = L.T("agent.tray.link"), MinHeight = 40 };
            linkItem.SetResourceReference(System.Windows.Controls.Control.ForegroundProperty, "--fg-strong");
            linkItem.Click += (_, _) => OpenLinkWindow();
            menu.Items.Add(linkItem);
        }

        _widgetWindow.ContextMenu = menu;
    }

    private static string FormatChatMenuText(int unread) =>
        unread > 0 ? L.T("agent.chat.menu_unread", unread) : L.T("agent.chat.menu");

    private void OpenRequest()
    {
        if (_vpsConnected) _ = OpenChatAsync("ask");
        else ServiceUrl.OpenRequestPage();
    }

    private async Task OpenChatAsync(string to)
    {
        if (!_vpsConnected)
        {
            ShowTrayNotice(L.T("agent.chat.offline"));
            return;
        }
        var outcome = await ServiceUrl.OpenChat(_httpClient, to);
        if (outcome == ChatOpenOutcome.Offline)
            ShowTrayNotice(L.T("agent.chat.offline"));
        else if (outcome == ChatOpenOutcome.Failed)
            ShowTrayNotice(L.T("agent.chat.open_failed"));
    }

    private void ShowTrayNotice(string message)
    {
        try { _notifyIcon.ShowBalloonTip(4000, L.T("agent.tray.name"), message, System.Windows.Forms.ToolTipIcon.Info); }
        catch { }
    }

    private async Task PollUnreadAsync()
    {
        try
        {
            var dto = await _httpClient.GetFromJsonAsync<UnreadResponse>(ServiceUrl.Api("chat/unread"));
            if (dto != null) ApplyUnread(dto.count);
        }
        catch { }
    }

    private void ApplyUnread(int count)
    {
        count = Math.Max(0, count);
        if (count == _unreadCount) return;
        _unreadCount = count;
        _app.Dispatcher.Invoke(() =>
        {
            _widgetWindow.SetUnread(count);
            if (_chatItem != null) _chatItem.Text = FormatChatMenuText(count);
            BuildWidgetMenu();
            UpdateTrayIcon();
        });
    }

    private void UpdateTrayIcon()
    {
        if (_unreadCount > 0)
        {
            _unreadTrayIcon ??= CreateBadgedTrayIcon();
            _notifyIcon.Icon = _unreadTrayIcon;
        }
        else
        {
            _notifyIcon.Icon = SystemIcons.Shield;
        }
    }

    private static Icon CreateBadgedTrayIcon()
    {
        using var bmp = new Bitmap(32, 32);
        using (var g = Graphics.FromImage(bmp))
        {
            g.SmoothingMode = System.Drawing.Drawing2D.SmoothingMode.AntiAlias;
            g.DrawIcon(SystemIcons.Shield, new Rectangle(0, 0, 32, 32));
            var border = ResolveThemeDrawingColor("--ink-950", 0x1F1412);
            var dot = ResolveThemeDrawingColor("--gold-400", 0x6AB4D8);
            using var borderBrush = new SolidBrush(border);
            using var dotBrush = new SolidBrush(dot);
            g.FillEllipse(borderBrush, 18, 0, 14, 14);
            g.FillEllipse(dotBrush, 20, 2, 10, 10);
        }
        var hIcon = bmp.GetHicon();
        try
        {
            using var temp = Icon.FromHandle(hIcon);
            return (Icon)temp.Clone();
        }
        finally
        {
            DestroyIcon(hIcon);
        }
    }

    private static Color ResolveThemeDrawingColor(string key, int fallbackBgr)
    {
        if (System.Windows.Application.Current?.TryFindResource(key) is System.Windows.Media.SolidColorBrush brush)
        {
            var c = brush.Color;
            return ColorTranslator.FromWin32((c.B << 16) | (c.G << 8) | c.R);
        }
        return ColorTranslator.FromWin32(fallbackBgr);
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
        _widgetWindow.RefreshUnreadTooltip();
    }

    /// <summary>Follows the admin's name from the PC, so popups and the widget name the admin instead of "parent".</summary>
    private void ApplyAdminName(string? name)
    {
        var clean = (name ?? "").Trim();
        if (clean.Length == 0 || clean == L.AdminName) return;

        L.Load(_app, L.Lang, clean);
        (UiPreferences.Load() with { AdminName = clean }).Save();
        BuildContextMenu();
        _widgetWindow.RefreshUnreadTooltip();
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
            ApplyAdminName(status.adminName);
            SetVpsConnected(status.vpsConnected);
            ApplyLink(status.link);
            if (status.isRestricted && status.vpsConnected)
                await PollUnreadAsync();
            else
                ApplyUnread(0);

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
        _unreadTrayIcon?.Dispose();
        _httpClient.Dispose();
        try
        {
            _widgetWindow?.Close();
        }
        catch { }
    }
}
