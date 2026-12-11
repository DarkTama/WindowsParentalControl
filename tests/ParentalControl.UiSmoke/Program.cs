// Usage: dotnet run --project tests/ParentalControl.UiSmoke -c Debug -- <empty output folder>
// Writes <case>-<theme>-<lang>.png for every case; any exception gives exit code 1.
// Never name a ParentalControl.Shared type here: Admin and Agent both define them.
using System.IO;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using ParentalControl.UiSmoke;

internal static class Program
{
    [STAThread]
    private static int Main(string[] args)
    {
        if (args.Length != 1)
        {
            Console.Error.WriteLine("Usage: ParentalControl.UiSmoke <output folder>");
            return 1;
        }

        var output = Directory.CreateDirectory(args[0]).FullName;
        var dataDir = Path.Combine(Path.GetTempPath(), "ParentalControlUiSmoke_" + Guid.NewGuid().ToString("N"));
        Environment.SetEnvironmentVariable("PARENTAL_CONTROL_DATA_DIR", dataDir);
        var current = "startup";
        try
        {
            var app = new Application { ShutdownMode = ShutdownMode.OnExplicitShutdown };
            var count = 0;
            foreach (var theme in new[] { "dark", "light" })
            foreach (var lang in new[] { "id", "en" })
            {
                app.Resources.MergedDictionaries.Clear();
                foreach (var name in new[] { theme == "dark" ? "Tokens.Dark" : "Tokens.Light", $"Strings.{lang}", "Controls" })
                    app.Resources.MergedDictionaries.Add(new ResourceDictionary
                    {
                        Source = new Uri($"/ParentalControl.Admin;component/Shared/{name}.xaml", UriKind.Relative)
                    });

                foreach (var (name, build) in ControlCases.All().Concat(AdminCases.All()).Concat(AdminCases.VpsCards()).Concat(WidgetCases.All()).Concat(DialogCases.All()))
                {
                    current = $"{name}-{theme}-{lang}";
                    Render(build(), Path.Combine(output, current + ".png"));
                    count++;
                }
            }
            Console.WriteLine($"Rendered {count} PNG files to {output}");
            return 0;
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine($"UI smoke failed at {current}: {ex}");
            return 1;
        }
        finally
        {
            try { if (Directory.Exists(dataDir)) Directory.Delete(dataDir, true); } catch { }
        }
    }

    /// <summary>A Window is never shown: its Content is laid out at the window's size. Other elements use their own size, else 960 wide.</summary>
    private static void Render(FrameworkElement element, string path)
    {
        var window = element as Window;
        var content = window == null ? element : (FrameworkElement)window.Content;

        var width = double.IsNaN(element.Width) ? 960 : element.Width;
        var height = element.Height;
        if (window != null)
        {
            if (window.SizeToContent is SizeToContent.Height or SizeToContent.WidthAndHeight) height = double.NaN;
            if (window.WindowStyle != WindowStyle.None)
            {
                // Take off the frame and title bar, so clipping shows up here too.
                width -= 16;
                if (!double.IsNaN(height)) height -= SystemParameters.WindowCaptionHeight + 16;
            }
        }

        // Two passes with a dispatcher drain in between, so bindings and templates settle.
        for (var pass = 0; pass < 2; pass++)
        {
            content.InvalidateMeasure();
            content.Measure(new Size(width, double.IsNaN(height) ? double.PositiveInfinity : height));
            content.Arrange(new Rect(0, 0, width, double.IsNaN(height) ? content.DesiredSize.Height : height));
            content.UpdateLayout();
            content.Dispatcher.Invoke(() => { }, DispatcherPriority.ContextIdle);
        }

        var size = new Size(width, double.IsNaN(height) ? content.DesiredSize.Height : height);
        var bitmap = new RenderTargetBitmap((int)Math.Ceiling(size.Width), (int)Math.Ceiling(size.Height), 96, 96, PixelFormats.Pbgra32);

        // Transparent windows (widget, prompt) get the theme background behind them.
        var background = window?.Background is SolidColorBrush { Color.A: > 0 } own
            ? own
            : (Brush)Application.Current.FindResource("--bg");
        var backdrop = new DrawingVisual();
        using (var context = backdrop.RenderOpen())
            context.DrawRectangle(background, null, new Rect(size));
        bitmap.Render(backdrop);
        bitmap.Render(content);

        var encoder = new PngBitmapEncoder();
        encoder.Frames.Add(BitmapFrame.Create(bitmap));
        using var file = File.Create(path);
        encoder.Save(file);
    }
}
