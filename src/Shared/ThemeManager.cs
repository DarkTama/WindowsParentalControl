using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Documents;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Media.Animation;
using System.Windows.Media.Imaging;
using Microsoft.Win32;
using ParentalControl.Core;

namespace ParentalControl.Shared;

/// <summary>Applies Tokens.Dark/Light to the app, following Windows when the mode is "system".</summary>
public static class ThemeManager
{
    private static readonly List<System.Windows.Window> Windows = new();
    private static System.Windows.Application? _app;
    private static bool _isLight;

    public static string Mode { get; private set; } = "system";

    /// <summary>Merges the tokens and Controls.xaml into the app. Strings are L.Load's job.</summary>
    public static void Init(System.Windows.Application app)
    {
        Shutdown();
        _app = app;
        Mode = UiPreferences.Load().Theme;
        _isLight = Resolve();
        SharedDictionaries.Put(app, "Tokens.", TokensName(_isLight));
        SharedDictionaries.Put(app, "Controls", "Controls");
        foreach (var window in Windows) ApplyTitleBar(window);
        SystemEvents.UserPreferenceChanged += OnUserPreferenceChanged;
    }

    public static void SetMode(string mode)
    {
        Mode = ThemeChoice.Normalize(mode);
        (UiPreferences.Load() with { Theme = Mode }).Save();
        Apply();
    }

    /// <summary>Keeps the window's title bar in step with the theme, and cross-fades a content Panel named ThemeRoot.</summary>
    public static void Attach(System.Windows.Window window)
    {
        if (Windows.Contains(window)) return;
        Windows.Add(window);
        window.SourceInitialized += (_, _) => ApplyTitleBar(window);
        window.Closed += (_, _) => Windows.Remove(window);
        ApplyTitleBar(window);
    }

    public static void Shutdown()
    {
        SystemEvents.UserPreferenceChanged -= OnUserPreferenceChanged;
        _app = null;
    }

    private static void OnUserPreferenceChanged(object sender, UserPreferenceChangedEventArgs e) =>
        _app?.Dispatcher.BeginInvoke(Apply); // raised off the UI thread

    private static string TokensName(bool light) => light ? "Tokens.Light" : "Tokens.Dark";

    private static bool Resolve()
    {
        int? appsUseLight = null;
        try
        {
            appsUseLight = Registry.GetValue(
                @"HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize",
                "AppsUseLightTheme", null) as int?;
        }
        catch { }
        return ThemeChoice.IsLight(Mode, appsUseLight);
    }

    private static void Apply()
    {
        if (_app == null) return;
        var light = Resolve();
        if (light == _isLight) return;
        _isLight = light;

        // Snapshot the old look first, swap the tokens, then fade the snapshot out over the new one.
        var fades = Windows.Select(Snapshot).ToList();
        SharedDictionaries.Put(_app, "Tokens.", TokensName(light));
        foreach (var window in Windows) ApplyTitleBar(window);
        foreach (var fade in fades) fade?.Start();
    }

    private static FadeAdorner? Snapshot(System.Windows.Window window)
    {
        if (!Motion.Enabled || !window.IsVisible
            || window.Content is not System.Windows.Controls.Panel { Name: "ThemeRoot" } root
            || root.ActualWidth <= 0 || root.ActualHeight <= 0
            || AdornerLayer.GetAdornerLayer(root) is not { } layer)
            return null;

        var size = new System.Windows.Size(root.ActualWidth, root.ActualHeight);
        var dpi = VisualTreeHelper.GetDpi(root);
        var visual = new DrawingVisual();
        using (var context = visual.RenderOpen())
        {
            var bounds = new Rect(size);
            context.DrawRectangle(window.Background, null, bounds);
            context.DrawRectangle(new VisualBrush(root), null, bounds);
        }
        var bitmap = new RenderTargetBitmap(
            (int)Math.Ceiling(size.Width * dpi.DpiScaleX), (int)Math.Ceiling(size.Height * dpi.DpiScaleY),
            dpi.PixelsPerInchX, dpi.PixelsPerInchY, PixelFormats.Pbgra32);
        bitmap.Render(visual);
        return new FadeAdorner(root, layer, bitmap);
    }

    private sealed class FadeAdorner : Adorner
    {
        private readonly AdornerLayer _layer;
        private readonly ImageSource _image;

        public FadeAdorner(UIElement element, AdornerLayer layer, ImageSource image) : base(element)
        {
            _layer = layer;
            _image = image;
            IsHitTestVisible = false;
        }

        public void Start()
        {
            _layer.Add(this);
            var fade = new DoubleAnimation(1, 0, TimeSpan.FromMilliseconds(200));
            fade.Completed += (_, _) => _layer.Remove(this);
            BeginAnimation(OpacityProperty, fade);
        }

        protected override void OnRender(DrawingContext context) =>
            context.DrawImage(_image, new Rect(AdornedElement.RenderSize));
    }

    private static void ApplyTitleBar(System.Windows.Window window)
    {
        var handle = new WindowInteropHelper(window).Handle;
        if (handle == IntPtr.Zero) return; // not shown yet: SourceInitialized calls again
        var dark = _app == null || _isLight ? 0 : 1;
        DwmSetWindowAttribute(handle, 20 /* DWMWA_USE_IMMERSIVE_DARK_MODE */, ref dark, sizeof(int));
    }

    [DllImport("dwmapi.dll")]
    private static extern int DwmSetWindowAttribute(IntPtr hwnd, int attribute, ref int value, int size);
}
