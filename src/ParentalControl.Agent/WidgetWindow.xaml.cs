using System.ComponentModel;
using System.Windows;
using System.Windows.Input;
using System.Windows.Controls;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Media.Animation;
using System.Windows.Threading;
using ParentalControl.Shared;
using WinFormsScreen = System.Windows.Forms.Screen;

namespace ParentalControl.Agent;

public partial class WidgetWindow : Window
{
    private const double FullWidth = 240, PillWidth = 145;

    private readonly DispatcherTimer _secondTimer;
    private readonly DispatcherTimer _fullscreenCheckTimer;
    private readonly DispatcherTimer _toastTimer;
    private DispatcherTimer? _previewTimer;

    private int _remainingSeconds;
    private bool _isLocked;
    private bool _isCurfewRestricted;
    private bool _isCollapsed;
    public bool IsCollapsed => _isCollapsed;

    private WidgetSettings _settings;
    private bool _isFullscreenActive;
    private bool _isPreviewActive;
    private double _savedUserLeft;
    private double _savedUserTop;
    private bool _savedUserCollapsed;
    private bool _isPulsing;
    private double _toastShift;
    private int _unreadCount;

    public Action? OnOpenRequest { get; set; }
    public Action? OnOpenChat { get; set; }

    public WidgetWindow()
    {
        InitializeComponent();

        _settings = WidgetSettings.Load();
        UserTitleText.Text = Environment.UserName;

        // Restore last dragged coordinates or default to top-right of primary work area
        if (_settings.LastUserX >= 0 && _settings.LastUserY >= 0)
        {
            Left = _settings.LastUserX;
            Top = _settings.LastUserY;
        }
        else
        {
            Left = Math.Max(20, SystemParameters.WorkArea.Right - 270);
            Top = 40;
        }
        _savedUserLeft = Left;
        _savedUserTop = Top;

        // 1-second countdown display timer
        _secondTimer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        _secondTimer.Tick += (s, e) => TickSecond();
        _secondTimer.Start();

        // 2-second fullscreen check timer
        _fullscreenCheckTimer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(2) };
        _fullscreenCheckTimer.Tick += (s, e) => CheckFullscreen();
        _fullscreenCheckTimer.Start();

        // Toast auto-dismiss timer (8 seconds)
        _toastTimer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(8) };
        _toastTimer.Tick += (s, e) =>
        {
            _toastTimer.Stop();
            SetToastVisible(false);
        };
    }

    private void Window_SourceInitialized(object? sender, EventArgs e)
    {
        try
        {
            var hwnd = new WindowInteropHelper(this).Handle;
            var hwndSource = HwndSource.FromHwnd(hwnd);
            if (hwndSource?.CompositionTarget != null)
            {
                hwndSource.CompositionTarget.BackgroundColor = Colors.Transparent;
            }
        }
        catch { }
    }

    private void Window_MouseLeftButtonDown(object sender, MouseButtonEventArgs e)
    {
        if (e.ButtonState == MouseButtonState.Pressed && !_isFullscreenActive && !_isPreviewActive)
        {
            var before = Left;
            DragMove();
            if (Left != before)
            {
                // The new place is the user's choice; the pill goes back to the window's left edge
                _toastShift = 0;
                CollapsedPanel.Margin = default;
            }
            _savedUserLeft = Left + _toastShift;
            _savedUserTop = Top;
            _settings.LastUserX = _savedUserLeft;
            _settings.LastUserY = Top;
            _settings.Save();
        }
    }

    public void UpdateData(int remainingSec, string curfew, bool isLocked, string username, bool isCurfewClamped = false)
    {
        Dispatcher.Invoke(() =>
        {
            _remainingSeconds = remainingSec;
            _isLocked = isLocked;
            _isCurfewRestricted = isCurfewClamped;
            UserTitleText.Text = !string.IsNullOrWhiteSpace(username) ? username : Environment.UserName;

            LockedIcon.Visibility = _isLocked ? Visibility.Visible : Visibility.Collapsed;
            CurfewIcon.Visibility = !_isLocked && _isCurfewRestricted ? Visibility.Visible : Visibility.Collapsed;

            // Resource references follow a language change at once; the server's own text is shown as sent.
            if (_isLocked)
                CurfewText.SetResourceReference(TextBlock.TextProperty, "agent.widget.locked");
            else if (string.IsNullOrWhiteSpace(curfew))
                CurfewText.SetResourceReference(TextBlock.TextProperty, "agent.widget.window_unknown");
            else
                CurfewText.Text = curfew;

            UpdateDisplay();
        });
    }

    public void UpdateBoard(TurnBoardDto? board)
    {
        Dispatcher.Invoke(() =>
        {
            var before = ExpandedPanel.ActualHeight;
            TurnBoardText.Visibility = board?.now == null ? Visibility.Collapsed : Visibility.Visible;
            if (board?.now != null)
                TurnBoardText.Text = board.next == null
                    ? L.T("agent.turn.board_none", board.now)
                    : L.T("agent.turn.board", board.now, board.next);

            // Docked at a bottom corner in full screen, the widget grows upwards.
            var bottom = _settings.CornerDock is CornerPreset.BottomLeft or CornerPreset.BottomRight;
            if (!_isFullscreenActive || _isCollapsed || !bottom) return;
            UpdateLayout();
            Top -= ExpandedPanel.ActualHeight - before;
        });
    }

    public void ShowDeclineToast(string reason, DateTime time)
    {
        Dispatcher.Invoke(() =>
        {
            if (string.IsNullOrWhiteSpace(reason))
                DeclineReasonText.SetResourceReference(TextBlock.TextProperty, "agent.widget.declined_default");
            else
                DeclineReasonText.Text = reason;
            DeclineTimeText.Text = $"{time:HH:mm:ss}";
            SetToastVisible(true);
            _toastTimer.Stop();
            _toastTimer.Start();
        });
    }

    private void CloseToast_Click(object sender, RoutedEventArgs e)
    {
        _toastTimer.Stop();
        SetToastVisible(false);
    }

    private void SetToastVisible(bool visible)
    {
        DeclineToastPanel.Visibility = visible ? Visibility.Visible : Visibility.Collapsed;
        UpdateWidth();
    }

    // The toast needs the full width, also under the mini pill. Height follows the content.
    // Near the right screen edge the window grows to the left, and the pill does not move.
    private void UpdateWidth()
    {
        ClearToastShift();
        var toast = DeclineToastPanel.Visibility == Visibility.Visible;
        Width = _isCollapsed && !toast ? PillWidth : FullWidth;
        if (!_isCollapsed || !toast || double.IsNaN(Left)) return;

        var scale = VisualTreeHelper.GetDpi(this).DpiScaleX;
        var pill = new System.Drawing.Rectangle((int)(Left * scale), (int)(Top * scale), (int)(PillWidth * scale), 1);
        var edge = WorkArea(WinFormsScreen.FromRectangle(pill)).Right;
        _toastShift = Math.Clamp(Left + FullWidth - edge, 0, FullWidth - PillWidth);
        Left -= _toastShift;
        CollapsedPanel.Margin = new Thickness(_toastShift, 0, 0, 0);
    }

    /// <summary>Puts Left back to where the pill is, before the position is read or replaced.</summary>
    private void ClearToastShift()
    {
        if (_toastShift == 0) return;
        Left += _toastShift;
        _toastShift = 0;
        CollapsedPanel.Margin = default;
    }

    /// <summary>A screen's work area in WPF units; Windows Forms reports pixels.</summary>
    private Rect WorkArea(WinFormsScreen screen)
    {
        var dpi = VisualTreeHelper.GetDpi(this);
        var area = screen.WorkingArea;
        return new Rect(area.X / dpi.DpiScaleX, area.Y / dpi.DpiScaleY, area.Width / dpi.DpiScaleX, area.Height / dpi.DpiScaleY);
    }

    private void TickSecond()
    {
        if (!_isLocked && _remainingSeconds > 0)
        {
            _remainingSeconds--;
        }
        UpdateDisplay();
    }

    private void UpdateDisplay()
    {
        var formatted = FormatTime(_remainingSeconds);
        CountdownText.Text = formatted;
        MiniCountdownText.Text = formatted;

        // Resource references, so a theme change recolours the current state.
        var almostOut = !_isLocked && _remainingSeconds <= 900;
        var fill = almostOut ? "--warning-bg" : "--surface";
        var line = almostOut ? "--warning" : "--line";
        var time = almostOut || _isLocked ? "--warning" : "--info";

        foreach (var panel in new[] { ExpandedPanel, CollapsedPanel })
        {
            panel.SetResourceReference(Border.BackgroundProperty, fill);
            panel.SetResourceReference(Border.BorderBrushProperty, line);
        }
        CountdownText.SetResourceReference(TextBlock.ForegroundProperty, time);
        MiniCountdownText.SetResourceReference(TextBlock.ForegroundProperty, time);
        // Muted text does not go on the warning fill.
        UserTitleText.SetResourceReference(TextBlock.ForegroundProperty, almostOut ? "--fg" : "--fg-muted");

        if (!_isLocked && _remainingSeconds <= 60 && Motion.Enabled) StartPulsing();
        else StopPulsing();
    }

    private void StartPulsing()
    {
        if (_isPulsing) return;
        _isPulsing = true;
        if (Resources["PulsingStoryboard"] is Storyboard sb)
        {
            sb.Begin(this, true);
        }
    }

    private void StopPulsing()
    {
        if (!_isPulsing) return;
        _isPulsing = false;
        if (Resources["PulsingStoryboard"] is Storyboard sb)
        {
            sb.Stop(this);
        }
        ExpandedPanel.Opacity = _isFullscreenActive || _isPreviewActive ? _settings.FullscreenOpacity : 1.0;
        CollapsedPanel.Opacity = _isFullscreenActive || _isPreviewActive ? _settings.FullscreenOpacity : 1.0;
    }

    private void CheckFullscreen()
    {
        if (_isPreviewActive) return;

        bool isFs = FullscreenDetector.IsForegroundFullscreen(out var mRect, out _);

        if (isFs && !_isFullscreenActive)
        {
            // Entered Fullscreen
            _isFullscreenActive = true;
            ClearToastShift();
            _savedUserLeft = Left;
            _savedUserTop = Top;
            _savedUserCollapsed = _isCollapsed;
            ApplyFullscreenLayout(_settings);
        }
        else if (!isFs && _isFullscreenActive)
        {
            // Exited Fullscreen
            _isFullscreenActive = false;
            RestoreUserLayout();
        }
    }

    private void ApplyFullscreenLayout(WidgetSettings settings)
    {
        var screens = WinFormsScreen.AllScreens;

        if (screens.Length > 1)
        {
            // Multi-Monitor Setup: Relocate to secondary display
            var targetIdx = Math.Min(settings.TargetMonitorIndex, screens.Length - 1);
            if (targetIdx == 0 && screens.Length > 1) targetIdx = 1; // Default to secondary if monitor 0 selected

            var targetScreen = screens[targetIdx];
            PositionAtCorner(WorkArea(targetScreen), settings.CornerDock);
            Opacity = settings.FullscreenOpacity;
        }
        else
        {
            // Single-Monitor Setup
            if (settings.AutoCollapseSingleScreen && !_isCollapsed)
            {
                SetCollapsedState(true);
            }
            var primary = WinFormsScreen.PrimaryScreen ?? screens[0];
            PositionAtCorner(WorkArea(primary), settings.CornerDock);
            Opacity = settings.FullscreenOpacity;
        }
    }

    private void PositionAtCorner(Rect workArea, CornerPreset corner)
    {
        const int margin = 16;
        ClearToastShift();
        var w = _isCollapsed ? PillWidth : FullWidth;
        UpdateLayout(); // the expanded height follows its content
        var h = _isCollapsed ? 36 : ExpandedPanel.ActualHeight;

        switch (corner)
        {
            case CornerPreset.TopRight:
                Left = workArea.Right - w - margin;
                Top = workArea.Top + margin;
                break;
            case CornerPreset.TopLeft:
                Left = workArea.Left + margin;
                Top = workArea.Top + margin;
                break;
            case CornerPreset.BottomRight:
                Left = workArea.Right - w - margin;
                Top = workArea.Bottom - h - margin;
                break;
            case CornerPreset.BottomLeft:
                Left = workArea.Left + margin;
                Top = workArea.Bottom - h - margin;
                break;
        }
        UpdateWidth();
    }

    private void RestoreUserLayout()
    {
        Opacity = 1.0;
        ClearToastShift();
        Left = _savedUserLeft;
        Top = _savedUserTop;
        if (_isCollapsed != _savedUserCollapsed)
        {
            SetCollapsedState(_savedUserCollapsed);
        }
        UpdateWidth();
    }

    public void TriggerPreview(WidgetSettings previewSettings)
    {
        _isPreviewActive = true;
        _previewTimer?.Stop();

        ClearToastShift();
        _savedUserLeft = Left;
        _savedUserTop = Top;
        _savedUserCollapsed = _isCollapsed;

        ApplyFullscreenLayout(previewSettings);

        _previewTimer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(8) };
        _previewTimer.Tick += (s, e) =>
        {
            _previewTimer.Stop();
            _previewTimer = null;
            _isPreviewActive = false;
            RestoreUserLayout();
        };
        _previewTimer.Start();
    }

    public void SetCollapsedState(bool collapse)
    {
        _isCollapsed = collapse;
        if (collapse)
        {
            ExpandedPanel.Visibility = Visibility.Collapsed;
            CollapsedPanel.Visibility = Visibility.Visible;
        }
        else
        {
            CollapsedPanel.Visibility = Visibility.Collapsed;
            ExpandedPanel.Visibility = Visibility.Visible;
        }
        UpdateWidth();
    }

    private static string FormatTime(int totalSec)
    {
        if (totalSec <= 0) return "00:00";
        var hours = totalSec / 3600;
        var minutes = (totalSec % 3600) / 60;
        var seconds = totalSec % 60;

        if (hours > 0)
        {
            return $"{hours}:{minutes:D2}:{seconds:D2}";
        }
        return $"{minutes:D2}:{seconds:D2}";
    }

    private void CollapseBtn_Click(object sender, RoutedEventArgs e)
    {
        SetCollapsedState(true);
    }

    private void ExpandBtn_Click(object sender, RoutedEventArgs e)
    {
        SetCollapsedState(false);
    }

    private void SettingsBtn_Click(object sender, RoutedEventArgs e)
    {
        var dlg = new FullscreenSettingsWindow(
            _settings,
            onSave: newSettings =>
            {
                _settings = newSettings;
                if (_isFullscreenActive) ApplyFullscreenLayout(_settings);
            },
            onPreview: previewSettings =>
            {
                TriggerPreview(previewSettings);
            });
        dlg.Owner = this;
        dlg.ShowDialog();
    }

    public void OpenSettings()
    {
        SettingsBtn_Click(this, new RoutedEventArgs());
    }

    private void RequestBtn_Click(object sender, RoutedEventArgs e)
    {
        if (OnOpenRequest != null) OnOpenRequest();
        else ServiceUrl.OpenRequestPage();
    }

    private void ChatBtn_Click(object sender, RoutedEventArgs e)
    {
        OnOpenChat?.Invoke();
    }

    public void SetUnread(int count)
    {
        Dispatcher.Invoke(() =>
        {
            _unreadCount = Math.Max(0, count);
            var vis = _unreadCount > 0 ? Visibility.Visible : Visibility.Collapsed;
            ChatUnreadDot.Visibility = vis;
            MiniUnreadDot.Visibility = vis;
            RefreshUnreadTooltip();
        });
    }

    public void RefreshUnreadTooltip()
    {
        var tip = _unreadCount > 0 ? L.T("agent.chat.unread_tip", _unreadCount) : null;
        ChatBtn.ToolTip = tip;
        CollapsedPanel.ToolTip = tip;
    }

    protected override void OnClosing(CancelEventArgs e)
    {
        e.Cancel = true;
        CollapseBtn_Click(this, new RoutedEventArgs());
    }
}
