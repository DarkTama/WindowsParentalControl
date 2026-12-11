using System.Net;
using System.Net.Sockets;
using ParentalControl.Core.Services;
using ParentalControl.Service;
using ParentalControl.Service.Web;

namespace ParentalControl.Tests.Phase4;

/// <summary>The real web host on a scratch port, started once and shared by the project 4 checks.</summary>
internal static class Phase4Host
{
    private static WebServerHost? _host;
    private static SessionTracker? _tracker;
    private static TelegramBotService? _telegram;

    public static int Port { get; private set; }
    public static HttpClient Http { get; private set; } = null!;
    public static SessionTracker Tracker => _tracker!;
    public static TelegramBotService Telegram => _telegram!;
    public static Serilog.ILogger Logger { get; } = new Serilog.LoggerConfiguration().CreateLogger();

    public static void Ensure()
    {
        if (_host != null) return;
        var probe = new TcpListener(IPAddress.Loopback, 0);
        probe.Start();
        Port = ((IPEndPoint)probe.LocalEndpoint).Port;
        probe.Stop();
        Environment.SetEnvironmentVariable("PARENTAL_CONTROL_WEB_PORT", Port.ToString());

        RequestSubmission.Connectivity = () => Task.FromResult(true);
        _tracker = new SessionTracker(Logger);
        _telegram = new TelegramBotService(Logger);
        _host = new WebServerHost(_tracker, _telegram, Logger);
        _host.StartAsync(CancellationToken.None).GetAwaiter().GetResult();
        Http = new HttpClient { BaseAddress = new Uri($"http://127.0.0.1:{Port}"), Timeout = TimeSpan.FromSeconds(15) };

        for (var i = 0; i < 100; i++)
        {
            try { if (Http.GetAsync("/request").GetAwaiter().GetResult().IsSuccessStatusCode) return; }
            catch (HttpRequestException) { }
            Thread.Sleep(100);
        }
        throw new InvalidOperationException("Web host did not start");
    }

    public static void Stop()
    {
        if (_host == null) return;
        _host.StopAsync(CancellationToken.None).GetAwaiter().GetResult();
        _host.Dispose();
        Http.Dispose();
        _host = null;
    }
}
