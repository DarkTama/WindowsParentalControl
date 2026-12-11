using System.Net;
using System.Net.Sockets;
using System.Net.WebSockets;
using System.Text;
using System.Text.Json;
using ParentalControl.Core.Vps;

namespace ParentalControl.Tests.Phase4;

/// <summary>A stand-in for the VPS end of the tunnel: an HttpListener that upgrades to a WebSocket.</summary>
internal sealed class FakeVps : IDisposable
{
    private readonly HttpListener _listener = new();
    public int Port { get; }
    public string? LastAuthorization { get; private set; }
    public WebSocket? Socket { get; private set; }

    public FakeVps()
    {
        var probe = new TcpListener(IPAddress.Loopback, 0);
        probe.Start();
        Port = ((IPEndPoint)probe.LocalEndpoint).Port;
        probe.Stop();
        _listener.Prefixes.Add($"http://localhost:{Port}/");
        _listener.Start();
    }

    public string Url => $"http://localhost:{Port}";

    /// <summary>Waits for the PC to connect (null on timeout).</summary>
    public WebSocket? Accept(TimeSpan wait)
    {
        var task = _listener.GetContextAsync();
        if (!task.Wait(wait)) return null;
        var ctx = task.Result;
        LastAuthorization = ctx.Request.Headers["Authorization"];
        Socket = ctx.AcceptWebSocketAsync(null).GetAwaiter().GetResult().WebSocket;
        return Socket;
    }

    public void Send(object message) =>
        Socket!.SendAsync(Encoding.UTF8.GetBytes(VpsProtocol.Serialize(message)), WebSocketMessageType.Text, true, CancellationToken.None).GetAwaiter().GetResult();

    /// <summary>The next message of this type; others are skipped. Null on timeout or close.</summary>
    public JsonElement? Next(string type, TimeSpan wait)
    {
        using var cts = new CancellationTokenSource(wait);
        try
        {
            while (true)
            {
                var buffer = new MemoryStream();
                var chunk = new byte[16 * 1024];
                WebSocketReceiveResult r;
                do
                {
                    r = Socket!.ReceiveAsync(chunk, cts.Token).GetAwaiter().GetResult();
                    if (r.MessageType == WebSocketMessageType.Close) return null;
                    buffer.Write(chunk, 0, r.Count);
                } while (!r.EndOfMessage);
                var doc = JsonDocument.Parse(buffer.ToArray()).RootElement.Clone();
                if (doc.TryGetProperty("type", out var t) && t.GetString() == type) return doc;
            }
        }
        catch (OperationCanceledException) { return null; }
    }

    public void Dispose()
    {
        try { Socket?.Abort(); } catch { }
        _listener.Close();
    }
}
