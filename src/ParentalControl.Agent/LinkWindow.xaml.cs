using System.IO;
using System.Net.Http;
using System.Net.Http.Json;
using System.Windows;
using System.Windows.Input;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using ParentalControl.Shared;

namespace ParentalControl.Agent;

/// <summary>What starting a link gave: a code to show, or the key of the message that says why not.</summary>
public sealed record LinkStart(string? Url, DateTime ExpiresAt, string? ErrorKey, string? Code = null, string? Address = null);

/// <summary>"waiting", "linked" or "expired".</summary>
public sealed record LinkStatus(string State, string? DeviceName);

/// <summary>The two service calls the window needs; the real ones go to the loopback API, the smoke test passes its own.</summary>
public sealed class LinkApi(Func<Task<LinkStart>> start, Func<Task<LinkStatus?>> status)
{
    public Task<LinkStart> StartAsync() => start();
    public Task<LinkStatus?> StatusAsync() => status();

    public static LinkApi ForService(HttpClient http) => new(
        async () =>
        {
            try
            {
                using var response = await http.PostAsync(ServiceUrl.Api("link/start"), null);
                if (response.IsSuccessStatusCode)
                {
                    var ok = await response.Content.ReadFromJsonAsync<StartDto>();
                    if (ok?.url is { Length: > 0 } url) return new LinkStart(url, ok.expiresAt ?? DateTime.Now.AddMinutes(2), null, ok.code, ok.address);
                    return new LinkStart(null, default, "agent.link.err_generic");
                }
                var code = (await response.Content.ReadFromJsonAsync<CodeDto>())?.code;
                return new LinkStart(null, default, code switch
                {
                    "vps.not_paired" => "agent.link.err_not_paired",
                    "vps.offline" => "agent.link.err_offline",
                    "vps.device_cap" => "agent.link.err_cap",
                    "vps.link_rate" => "agent.link.err_rate",
                    "link.not_allowed" => "agent.link.err_not_allowed",
                    _ => "agent.link.err_generic"
                });
            }
            catch
            {
                return new LinkStart(null, default, "agent.link.err_generic");
            }
        },
        async () =>
        {
            try
            {
                var dto = await http.GetFromJsonAsync<StatusDto>(ServiceUrl.Api("link/status"));
                return dto == null ? null : new LinkStatus(dto.state ?? "waiting", dto.deviceName);
            }
            catch { return null; }
        });

    private sealed record StartDto(string? url, DateTime? expiresAt, string? code, string? address = null);
    private sealed record CodeDto(string? code);
    private sealed record StatusDto(string? state, string? deviceName);
}

/// <summary>
/// "Hubungkan HP": a single-use QR code for 2 minutes. It waits for the phone, counts down, and offers a new code when
/// the time is up. Nothing here moves: the countdown is text only.
/// </summary>
public enum LinkWindowMode
{
    /// <summary>Opened from the tray or widget.</summary>
    Manual,
    /// <summary>Opened by itself; "Remind" mode: offers "Nanti".</summary>
    Remind,
    /// <summary>Opened by itself; "Required" mode: no "Nanti".</summary>
    Required
}

public partial class LinkWindow : Window
{
    private readonly Action? _onLater;
    private readonly LinkApi _api;
    private readonly DispatcherTimer _timer;
    private DateTime _deadline;
    private bool _waiting;
    private bool _polling;
    private int _tick;

    public LinkWindow(LinkApi api, LinkWindowMode mode = LinkWindowMode.Manual, Action? onLater = null)
    {
        InitializeComponent();
        ThemeManager.Attach(this);
        _api = api;
        _onLater = onLater;
        Mode = mode;
        LaterButton.Visibility = mode == LinkWindowMode.Remind ? Visibility.Visible : Visibility.Collapsed;
        NoteText.Visibility = mode == LinkWindowMode.Required ? Visibility.Visible : Visibility.Collapsed;
        _timer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        _timer.Tick += async (_, _) => await OnTickAsync();
        Closed += (_, _) => _timer.Stop();
    }

    private async void Window_Loaded(object sender, RoutedEventArgs e)
    {
        PromptDialogWindow.CenterOnScreen(this, -1);
        Activate();
        await RegenerateAsync();
    }

    /// <summary>Asks for a fresh code and shows it. Failures show their message instead of a code.</summary>
    public async Task RegenerateAsync()
    {
        _timer.Stop();
        _waiting = false;
        RegenerateButton.Visibility = Visibility.Collapsed;
        CodePanel.Visibility = Visibility.Collapsed;
        QrImage.Source = null;
        QrPlaceholder.Visibility = Visibility.Visible;
        StatusText.SetResourceReference(System.Windows.Controls.TextBlock.ForegroundProperty, "--fg-strong");
        StatusText.Text = L.T("agent.link.loading");
        DetailText.Text = "";

        var start = await _api.StartAsync();
        if (start.Url == null) { ShowError(start.ErrorKey ?? "agent.link.err_generic"); return; }
        ShowCode(start.Url, start.ExpiresAt, start.Code, start.Address);
    }

    /// <summary>"123456" as "123 456"; anything that is not six digits is shown as it is.</summary>
    public static string GroupCode(string code) =>
        code.Length == 6 && code.All(char.IsAsciiDigit) ? code[..3] + " " + code[3..] : code;

    /// <summary>The hint sentence with the address as its own bold run; "{0}" in the string marks where it goes.</summary>
    public void ShowHint(string? address)
    {
        HintText.Inlines.Clear();
        if (string.IsNullOrEmpty(address)) { HintText.Inlines.Add(new System.Windows.Documents.Run(L.T("agent.link.hint_noaddr"))); return; }
        var parts = L.T("agent.link.hint").Split("{0}", 2);
        HintText.Inlines.Add(new System.Windows.Documents.Run(parts[0]));
        HintText.Inlines.Add(new System.Windows.Documents.Run(address) { FontWeight = FontWeights.Bold });
        if (parts.Length > 1) HintText.Inlines.Add(new System.Windows.Documents.Run(parts[1]));
    }

    public void ShowCode(string url, DateTime expiresAt, string? code = null, string? address = null)
    {
        ShowHint(address);
        CodePanel.Visibility = string.IsNullOrEmpty(code) ? Visibility.Collapsed : Visibility.Visible;
        CodeText.Text = string.IsNullOrEmpty(code) ? "" : GroupCode(code);
        HintText.Visibility = Visibility.Visible;
        QrImage.Source = LinkQr.Render(url, 280);
        QrPlaceholder.Visibility = Visibility.Collapsed;
        RegenerateButton.Visibility = Visibility.Collapsed;
        StatusText.SetResourceReference(System.Windows.Controls.TextBlock.ForegroundProperty, "--fg-strong");
        StatusText.Text = L.T("agent.link.waiting");
        // A deadline rather than a counter, so sleep does not stretch the time.
        _deadline = expiresAt.ToUniversalTime();
        _waiting = true;
        _tick = 0;
        ShowTimeLeft();
        _timer.Start();
    }

    public void ShowLinked(string deviceName)
    {
        CodePanel.Visibility = Visibility.Collapsed;
        _waiting = false;
        _timer.Stop();
        QrImage.Source = null;
        QrPlaceholder.Visibility = Visibility.Visible;
        QrPlaceholder.Text = L.T("agent.link.linked_done");
        HintText.Visibility = Visibility.Collapsed;
        StatusText.Text = L.T("agent.link.linked", deviceName);
        StatusText.SetResourceReference(System.Windows.Controls.TextBlock.ForegroundProperty, "--success");
        DetailText.Text = "";
        RegenerateButton.Visibility = Visibility.Collapsed;
    }

    public void ShowExpired()
    {
        CodePanel.Visibility = Visibility.Collapsed;
        _waiting = false;
        _timer.Stop();
        QrImage.Source = null;
        QrPlaceholder.Visibility = Visibility.Collapsed;
        StatusText.Text = L.T("agent.link.expired");
        DetailText.Text = "";
        RegenerateButton.Visibility = Visibility.Visible;
    }

    public void ShowError(string key)
    {
        CodePanel.Visibility = Visibility.Collapsed;
        _waiting = false;
        _timer.Stop();
        QrImage.Source = null;
        QrPlaceholder.Text = L.T(key);
        QrPlaceholder.Visibility = Visibility.Visible;
        StatusText.Text = "";
        DetailText.Text = "";
        // Only a retry makes sense for errors that can pass; a pairing problem is for the parent.
        RegenerateButton.Visibility = key is "agent.link.err_generic" or "agent.link.err_rate" or "agent.link.err_offline"
            ? Visibility.Visible : Visibility.Collapsed;
    }

    private void ShowTimeLeft()
    {
        var left = TimeSpan.FromSeconds(Math.Max(0, Math.Ceiling((_deadline - DateTime.UtcNow).TotalSeconds)));
        DetailText.Text = L.T("agent.link.countdown", $"{(int)left.TotalMinutes}:{left.Seconds:D2}");
    }

    private async Task OnTickAsync()
    {
        if (!_waiting) return;
        if (DateTime.UtcNow >= _deadline) { ShowExpired(); return; }
        ShowTimeLeft();

        // Ask the service every other second whether the phone has joined.
        if (++_tick % 2 != 0 || _polling) return;
        _polling = true;
        try
        {
            var status = await _api.StatusAsync();
            if (!_waiting || status == null) return;
            if (status.State == "linked") ShowLinked(status.DeviceName ?? "");
        }
        finally { _polling = false; }
    }

    private void Window_MouseLeftButtonDown(object sender, MouseButtonEventArgs e)
    {
        if (e.ButtonState == MouseButtonState.Pressed) DragMove();
    }

    public LinkWindowMode Mode { get; }

    /// <summary>"Nanti": the service stores today's date and the window stays closed until tomorrow.</summary>
    private void Later_Click(object sender, RoutedEventArgs e)
    {
        _onLater?.Invoke();
        Close();
    }

    private async void Regenerate_Click(object sender, RoutedEventArgs e) => await RegenerateAsync();

    private void Close_Click(object sender, RoutedEventArgs e) => Close();
}

/// <summary>Draws the link as a QR code with a quiet zone, scaled to whole pixels per module.</summary>
public static class LinkQr
{
    public static BitmapSource Render(string url, int targetPixels)
    {
        using var generator = new QRCoder.QRCodeGenerator();
        using var data = generator.CreateQrCode(url, QRCoder.QRCodeGenerator.ECCLevel.M);
        // The matrix already includes the quiet zone of 4 modules per side.
        var modules = data.ModuleMatrix.Count;
        var perModule = Math.Max(1, (int)Math.Ceiling(targetPixels / (double)modules));
        var png = new QRCoder.PngByteQRCode(data).GetGraphic(perModule, [0, 0, 0], [255, 255, 255], true);
        var image = new BitmapImage();
        image.BeginInit();
        image.CacheOption = BitmapCacheOption.OnLoad;
        image.StreamSource = new MemoryStream(png);
        image.EndInit();
        image.Freeze();
        return image;
    }
}
