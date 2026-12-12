using System.Windows;
using System.Windows.Threading;
using ParentalControl.Shared;

namespace ParentalControl.Agent;

/// <summary>
/// The cover: shown when the free minutes of an unlinked child are used up. Full screen, topmost, a large code that is
/// renewed by itself, and a countdown to the automatic sign-out. It closes only when the service says the cover is over
/// (<see cref="CloseCover"/>) or the child signs out.
/// </summary>
public partial class LinkCoverWindow : Window
{
    private readonly LinkApi _api;
    private readonly Action? _onExit;
    private readonly DispatcherTimer _timer;
    private DateTime _deadline;
    private bool _waiting;
    private bool _polling;
    private bool _starting;
    private bool _allowClose;
    private int _tick;
    private string? _address;

    public LinkCoverWindow(LinkApi api, Action? onExit = null)
    {
        InitializeComponent();
        ThemeManager.Attach(this);
        _api = api;
        _onExit = onExit;
        _timer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        _timer.Tick += async (_, _) => await OnTickAsync();
        Closed += (_, _) => _timer.Stop();
        ShowHint(null);
    }

    /// <summary>Called by the agent controller; the real window fills the screen, the smoke test keeps the design size.</summary>
    public void GoFullScreen()
    {
        WindowStartupLocation = WindowStartupLocation.Manual;
        Left = 0; Top = 0;
        Width = SystemParameters.PrimaryScreenWidth;
        Height = SystemParameters.PrimaryScreenHeight;
        WindowState = WindowState.Maximized;
    }

    private async void Window_Loaded(object sender, RoutedEventArgs e)
    {
        Activate();
        await StartAsync();
    }

    public async Task StartAsync()
    {
        if (_starting) return;
        _starting = true;
        try
        {
            _timer.Stop();
            _waiting = false;
            CodePanel.Visibility = Visibility.Collapsed;
            QrImage.Source = null;
            QrPlaceholder.Text = L.T("agent.link.loading");
            QrPlaceholder.Visibility = Visibility.Visible;
            StatusText.Text = "";
            DetailText.Text = "";
            var start = await _api.StartAsync();
            if (start.Url == null) { ShowError(start.ErrorKey ?? "agent.link.err_generic"); return; }
            ShowCode(start.Url, start.ExpiresAt, start.Code, start.Address);
        }
        finally { _starting = false; }
    }

    public void ShowHint(string? address)
    {
        _address = address;
        HintText.Inlines.Clear();
        if (string.IsNullOrEmpty(address)) { HintText.Inlines.Add(new System.Windows.Documents.Run(L.T("agent.link.cover_hint_noaddr"))); return; }
        var parts = L.T("agent.link.cover_hint").Split("{0}", 2);
        HintText.Inlines.Add(new System.Windows.Documents.Run(parts[0]));
        HintText.Inlines.Add(new System.Windows.Documents.Run(address) { FontWeight = FontWeights.Bold });
        if (parts.Length > 1) HintText.Inlines.Add(new System.Windows.Documents.Run(parts[1]));
    }

    public void ShowCode(string url, DateTime expiresAt, string? code = null, string? address = null)
    {
        ShowHint(address);
        CodePanel.Visibility = string.IsNullOrEmpty(code) ? Visibility.Collapsed : Visibility.Visible;
        CodeText.Text = string.IsNullOrEmpty(code) ? "" : LinkWindow.GroupCode(code);
        QrImage.Source = LinkQr.Render(url, 330);
        QrPlaceholder.Visibility = Visibility.Collapsed;
        StatusText.Text = L.T("agent.link.waiting");
        _deadline = expiresAt.ToUniversalTime();
        _waiting = true;
        _tick = 0;
        ShowTimeLeft();
        _timer.Start();
    }

    public void ShowError(string key)
    {
        _waiting = false;
        CodePanel.Visibility = Visibility.Collapsed;
        QrImage.Source = null;
        QrPlaceholder.Text = L.T(key);
        QrPlaceholder.Visibility = Visibility.Visible;
        StatusText.Text = "";
        DetailText.Text = "";
        // A new code is tried again in a few seconds; the cover must keep trying while the VPS is not reachable.
        _deadline = DateTime.UtcNow.AddSeconds(8);
        _tick = 0;
        _timer.Start();
    }

    /// <summary>Seconds until the automatic sign-out as the service counts it; null hides the line.</summary>
    public void SetLogoffSeconds(int? seconds)
    {
        if (seconds is not { } s) { LogoffText.Text = ""; return; }
        LogoffText.Text = L.T("agent.link.cover_logoff", $"{s / 60}:{s % 60:D2}");
    }

    private void ShowTimeLeft()
    {
        var left = TimeSpan.FromSeconds(Math.Max(0, Math.Ceiling((_deadline - DateTime.UtcNow).TotalSeconds)));
        DetailText.Text = L.T("agent.link.countdown", $"{(int)left.TotalMinutes}:{left.Seconds:D2}");
    }

    private async Task OnTickAsync()
    {
        if (DateTime.UtcNow >= _deadline)
        {
            _timer.Stop();
            await StartAsync();
            return;
        }
        if (!_waiting) return;
        ShowTimeLeft();
        if (++_tick % 2 != 0 || _polling) return;
        _polling = true;
        try
        {
            // "linked" is picked up here; the controller closes the cover when the service's state turns to none.
            var status = await _api.StatusAsync();
            if (_waiting && status is { State: "linked" })
            {
                _waiting = false;
                StatusText.Text = L.T("agent.link.linked", status.DeviceName ?? "");
                DetailText.Text = "";
            }
        }
        finally { _polling = false; }
    }

    /// <summary>The service says the cover is over (the child linked a phone, or the day changed).</summary>
    public void CloseCover()
    {
        _allowClose = true;
        Close();
    }

    private void Window_Closing(object? sender, System.ComponentModel.CancelEventArgs e)
    {
        if (!_allowClose) e.Cancel = true; // Alt+F4 does not close the cover
    }

    private void Window_Deactivated(object? sender, EventArgs e)
    {
        if (_allowClose || !IsLoaded) return;
        Dispatcher.BeginInvoke(() => { Topmost = true; Activate(); }, DispatcherPriority.Background);
    }

    private void Exit_Click(object sender, RoutedEventArgs e)
    {
        _onExit?.Invoke();
    }
}
