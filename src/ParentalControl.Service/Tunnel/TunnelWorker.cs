using System.Collections.Concurrent;
using System.Net.WebSockets;
using System.Text.Json;
using Microsoft.Extensions.Hosting;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Core.Vps;

namespace ParentalControl.Service.Tunnel;

/// <summary>A PC to VPS call that failed: the VPS is not connected, did not answer, or answered with an error.</summary>
public sealed class VpsCallException(string code) : Exception(code)
{
    public const string Offline = "vps.offline";
    public string Code { get; } = code;
}

/// <summary>What the admin facade needs from the tunnel, whatever carries it.</summary>
public interface ITunnelRpc
{
    bool Connected { get; }
    Task<JsonElement?> CallAsync(string op, object? args, CancellationToken ct);
}

/// <summary>
/// Owns the outbound WebSocket to the VPS: connect, hello, replay allow-listed requests on loopback, answer calls,
/// apply queued asks, reconnect with backoff. The VPS is a front door; rules and data stay on this PC.
/// </summary>
public sealed class TunnelWorker : BackgroundService, ITunnelRpc
{
    public const string DefaultPath = "/tunnel";
    /// <summary>How often settings and the child list are re-read. A field so the checks can shorten it.</summary>
    public static TimeSpan SettingsReload = TimeSpan.FromSeconds(10);
    /// <summary>App-level ping every 20 s; a VPS that has answered one and then goes silent for 45 s is dead
    /// (.NET 8 ClientWebSocket has no KeepAliveTimeout). Fields so the checks can shorten them.</summary>
    public static TimeSpan PingEvery = TimeSpan.FromSeconds(20);
    public static TimeSpan DeadAfter = TimeSpan.FromSeconds(45);
    private static readonly TimeSpan CallTimeout = TimeSpan.FromSeconds(15);

    /// <summary>The running worker, for the admin facade. Null until the host has started it.</summary>
    public static ITunnelRpc? Current { get; private set; }

    private readonly SessionTracker _tracker;
    private readonly TelegramBotService _telegram;
    private readonly Serilog.ILogger _logger;
    private readonly HttpClient _loopback = TunnelReplay.CreateLoopbackClient();
    private readonly SemaphoreSlim _sendLock = new(1, 1);
    private readonly ConcurrentDictionary<string, TaskCompletionSource<Reply>> _calls = new();
    private volatile ClientWebSocket? _socket;
    private volatile bool _connected;
    private int _announced; // 1 while VPS_CONNECTED is the last event logged

    public TunnelWorker(SessionTracker tracker, TelegramBotService telegram, Serilog.ILogger logger)
    {
        _tracker = tracker;
        _telegram = telegram;
        _logger = logger;
        Current = this;
        Chat.ChatBridge.Attach();
        Chat.ChatBridge.Sessions = () => _tracker.ActiveSessions.Values;
    }

    public bool Connected => _connected;

    /// <summary>Reconnect delay: 1 s doubling to 60 s, plus up to a quarter more so PCs do not reconnect in step.</summary>
    public static int Backoff(int attempt)
    {
        var step = Math.Min(60_000L, 1000L << Math.Clamp(attempt - 1, 0, 6));
        return (int)Math.Min(60_000L, step + Random.Shared.NextInt64(0, step / 4 + 1));
    }

    /// <summary>The wss address for a vps_url, or null when it is not usable. Plain ws only for localhost.</summary>
    public static Uri? TunnelUri(string? vpsUrl, string? path)
    {
        if (!VpsPairing.TryNormalizeUrl(vpsUrl, out var normalized)) return null;
        var uri = new Uri(normalized);
        var p = string.IsNullOrWhiteSpace(path) ? DefaultPath : path.Trim();
        if (!p.StartsWith('/')) p = "/" + p;
        var scheme = uri.Scheme == Uri.UriSchemeHttps ? "wss" : "ws";
        return new Uri($"{scheme}://{uri.Authority}{p}");
    }

    private sealed record Config(bool Enabled, string Url, string? Path, string? Secret)
    {
        public static Config Load() => new(
            SettingsRepository.IsVpsEnabled(),
            SettingsRepository.Get(SettingsRepository.KeyVpsUrl, ""),
            SettingsRepository.Get("vps_tunnel_path", ""),
            VpsSecretStore.Load());
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        var attempt = 0;
        while (!stoppingToken.IsCancellationRequested)
        {
            try
            {
                var config = Config.Load();
                var uri = config.Enabled && !string.IsNullOrEmpty(config.Secret) ? TunnelUri(config.Url, config.Path) : null;
                if (uri == null)
                {
                    attempt = 0;
                    await Task.Delay(SettingsReload, stoppingToken);
                    continue;
                }

                var welcomed = await RunSessionAsync(uri, config, stoppingToken);
                attempt = welcomed ? 1 : attempt + 1;
            }
            catch (OperationCanceledException) when (stoppingToken.IsCancellationRequested)
            {
                break;
            }
            catch (Exception e)
            {
                attempt++;
                _logger.Warning("VPS tunnel failed: {Error}", e.GetType().Name);
            }

            try { await Task.Delay(Backoff(Math.Max(1, attempt)), stoppingToken); }
            catch (OperationCanceledException) { break; }
        }
    }

    /// <summary>One connection. True when the VPS welcomed us (so the next retry starts from the short delay).</summary>
    private async Task<bool> RunSessionAsync(Uri uri, Config config, CancellationToken stop)
    {
        using var ws = new ClientWebSocket();
        ws.Options.SetRequestHeader("Authorization", "Bearer " + config.Secret);
        ws.Options.KeepAliveInterval = TimeSpan.FromSeconds(20);
        if (uri.IsLoopback && uri.Host.Equals("localhost", StringComparison.OrdinalIgnoreCase)
            && Environment.GetEnvironmentVariable(VpsPairing.InsecureEnv) == "1")
            ws.Options.RemoteCertificateValidationCallback = (_, _, _, _) => true;

        using var session = CancellationTokenSource.CreateLinkedTokenSource(stop);
        var welcomed = false;
        Task? bridge = null;
        try
        {
            using (var connectTimeout = CancellationTokenSource.CreateLinkedTokenSource(session.Token))
            {
                connectTimeout.CancelAfter(TimeSpan.FromSeconds(20));
                await ws.ConnectAsync(uri, connectTimeout.Token);
            }
            _socket = ws;

            var replay = TunnelReplay.ForPort(WebAddress.Port(Environment.GetEnvironmentVariable("PARENTAL_CONTROL_WEB_PORT")), _loopback);
            var watcher = WatchSettingsAsync(config, session);
            var lastRx = new long[] { Environment.TickCount64 };
            var ponged = new bool[1];
            var pinger = PingAsync(ws, session, lastRx, ponged);
            await SendHelloAsync(ws, session.Token);

            while (ws.State == WebSocketState.Open && !session.IsCancellationRequested)
            {
                var text = await ReceiveAsync(ws, session.Token);
                if (text == null) break;
                Interlocked.Exchange(ref lastRx[0], Environment.TickCount64);
                var kind = PeekType(text);
                switch (kind)
                {
                    case "pong":
                        ponged[0] = true;
                        break;
                    case "welcome":
                        welcomed = true;
                        if (Interlocked.Exchange(ref _announced, 1) == 0) EventRepository.LogEvent("", EventType.VPS_CONNECTED, "");
                        _connected = true;
                        // The mandatory phone link only caps a child while the VPS can be reached.
                        LinkRuntime.TunnelConnected = true;
                        bridge ??= Chat.ChatBridge.RunAsync(session.Token);
                        // The VPS keeps its own copy of the chat switch; resend it on every connect (the reply is read by this loop).
                        _ = Task.Run(() => ParentalControl.Service.Web.WebServerHost.ForwardChatSettingsAsync(this));
                        break;
                    case "req":
                        _ = Task.Run(() => AnswerRequestAsync(ws, VpsProtocol.Parse<Req>(text), replay, session.Token), session.Token);
                        break;
                    case "call":
                        _ = Task.Run(() => AnswerCallAsync(ws, VpsProtocol.Parse<Call>(text), session.Token), session.Token);
                        break;
                    case "reply":
                        var reply = VpsProtocol.Parse<Reply>(text);
                        if (_calls.TryRemove(reply.Id, out var waiter)) waiter.TrySetResult(reply);
                        break;
                    case "queue":
                        // In order, one at a time: the VPS sends the next one after our ack.
                        var ack = await QueueApply.ApplyAsync(VpsProtocol.Parse<QueueItem>(text), _tracker, _telegram, _logger);
                        await SendAsync(ws, ack, session.Token);
                        break;
                }
            }
            session.Cancel();
            await Task.WhenAll(watcher, pinger).WaitAsync(TimeSpan.FromSeconds(1)).ContinueWith(_ => { }, TaskScheduler.Default);
        }
        finally
        {
            _socket = null;
            foreach (var key in _calls.Keys)
                if (_calls.TryRemove(key, out var waiter)) waiter.TrySetException(new VpsCallException(VpsCallException.Offline));
            if (Interlocked.Exchange(ref _announced, 0) == 1) EventRepository.LogEvent("", EventType.VPS_DISCONNECTED, "");
            _connected = false;
            LinkRuntime.TunnelConnected = false;
        }
        return welcomed;
    }

    /// <summary>Sends {"type":"ping"} every PingEvery and ends the session when the VPS, having answered before, stays silent for DeadAfter.</summary>
    private async Task PingAsync(ClientWebSocket ws, CancellationTokenSource session, long[] lastRx, bool[] ponged)
    {
        try
        {
            while (!session.IsCancellationRequested)
            {
                await Task.Delay(PingEvery, session.Token);
                if (ponged[0] && Environment.TickCount64 - Interlocked.Read(ref lastRx[0]) > DeadAfter.TotalMilliseconds)
                {
                    _logger.Warning("VPS tunnel silent, reconnecting");
                    session.Cancel();
                    return;
                }
                await SendAsync(ws, new Ping(), session.Token);
            }
        }
        catch (OperationCanceledException) { }
        catch (Exception e) { _logger.Warning("VPS ping failed: {Error}", e.GetType().Name); session.Cancel(); }
    }

    /// <summary>Reloads settings every 10 s: a changed address, secret or switch ends the session; a changed child list resends hello.</summary>
    private async Task WatchSettingsAsync(Config started, CancellationTokenSource session)
    {
        var sentChildren = ChildrenKey();
        try
        {
            while (!session.IsCancellationRequested)
            {
                await Task.Delay(SettingsReload, session.Token);
                if (Config.Load() != started) { session.Cancel(); return; }
                var now = ChildrenKey();
                if (now != sentChildren && _socket is { State: WebSocketState.Open } ws)
                {
                    sentChildren = now;
                    await SendHelloAsync(ws, session.Token);
                }
            }
        }
        catch (OperationCanceledException) { }
        catch (Exception e) { _logger.Warning("VPS settings watch failed: {Error}", e.GetType().Name); session.Cancel(); }
    }

    private static List<HelloChild> Children() =>
        UserRepository.GetAll().Where(u => u.IsRestricted).OrderBy(u => u.Sid, StringComparer.Ordinal)
            .Select(u => new HelloChild(u.Sid, u.Username)).ToList();

    private static string ChildrenKey() => string.Join("|", Children().Select(c => c.Sid + "=" + c.Name));

    private Task SendHelloAsync(ClientWebSocket ws, CancellationToken ct) =>
        SendAsync(ws, new Hello(VpsProtocol.Version, AppVersion.DisplayName, Children()), ct);

    private async Task AnswerRequestAsync(ClientWebSocket ws, Req req, TunnelReplay replay, CancellationToken ct)
    {
        try
        {
            var res = await replay.HandleAsync(req, ct);
            await SendAsync(ws, res, ct);
        }
        catch (OperationCanceledException) { }
        catch (Exception e) { _logger.Warning("VPS request replay failed: {Error}", e.GetType().Name); }
    }

    private async Task AnswerCallAsync(ClientWebSocket ws, Call call, CancellationToken ct)
    {
        try
        {
            var known = call.Op == Chat.ChatBridge.OpUnread
                ? Chat.ChatBridge.HandleUnread(call.Args)
                : await VpsNotices.HandleAsync(call.Op, call.Args, _telegram, _logger);
            await SendAsync(ws, known ? new Reply(call.Id, true, null) : new Reply(call.Id, false, null, "unsupported_op"), ct);
        }
        catch (OperationCanceledException) { }
        catch (Exception e)
        {
            _logger.Warning("VPS call {Op} failed: {Error}", call.Op, e.GetType().Name);
            try { await SendAsync(ws, new Reply(call.Id, false, null, "failed"), ct); } catch { }
        }
    }

    public async Task<JsonElement?> CallAsync(string op, object? args, CancellationToken ct)
    {
        var ws = _socket;
        if (!_connected || ws is not { State: WebSocketState.Open }) throw new VpsCallException(VpsCallException.Offline);

        var id = "p-" + Guid.NewGuid().ToString("N");
        var waiter = new TaskCompletionSource<Reply>(TaskCreationOptions.RunContinuationsAsynchronously);
        _calls[id] = waiter;
        try
        {
            var element = JsonSerializer.SerializeToElement(args ?? new { }, VpsProtocol.Json);
            await SendAsync(ws, new Call(id, op, element), ct);
            var reply = await waiter.Task.WaitAsync(CallTimeout, ct);
            if (!reply.Ok) throw new VpsCallException(string.IsNullOrEmpty(reply.Error) ? "failed" : reply.Error);
            return reply.Data;
        }
        catch (TimeoutException) { throw new VpsCallException("vps.timeout"); }
        catch (WebSocketException) { throw new VpsCallException(VpsCallException.Offline); }
        finally { _calls.TryRemove(id, out _); }
    }

    private async Task SendAsync<T>(ClientWebSocket ws, T message, CancellationToken ct)
    {
        var bytes = System.Text.Encoding.UTF8.GetBytes(VpsProtocol.Serialize(message));
        await _sendLock.WaitAsync(ct);
        try
        {
            if (ws.State == WebSocketState.Open)
                await ws.SendAsync(bytes, WebSocketMessageType.Text, true, ct);
        }
        finally { _sendLock.Release(); }
    }

    /// <summary>One whole text message, or null when the peer closed. A message over the protocol limit ends the session.</summary>
    private static async Task<string?> ReceiveAsync(WebSocket ws, CancellationToken ct)
    {
        using var buffer = new MemoryStream();
        var chunk = new byte[32 * 1024];
        while (true)
        {
            var result = await ws.ReceiveAsync(chunk, ct);
            if (result.MessageType == WebSocketMessageType.Close) return null;
            buffer.Write(chunk, 0, result.Count);
            if (buffer.Length > VpsProtocol.MaxMessageBytes) throw new InvalidDataException("tunnel message too large");
            if (result.EndOfMessage) break;
        }
        return System.Text.Encoding.UTF8.GetString(buffer.GetBuffer(), 0, (int)buffer.Length);
    }

    private static string PeekType(string json)
    {
        try
        {
            using var doc = JsonDocument.Parse(json);
            return doc.RootElement.TryGetProperty("type", out var t) ? t.GetString() ?? "" : "";
        }
        catch (JsonException) { return ""; }
    }
}
