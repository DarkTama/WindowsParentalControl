using System.Net.Http.Headers;
using ParentalControl.Core.Vps;

namespace ParentalControl.Service.Tunnel;

/// <summary>Replays a request from the VPS on this service's own loopback listener, with the proof the gate wants.</summary>
public sealed class TunnelReplay
{
    public static readonly TimeSpan Timeout = TimeSpan.FromSeconds(25);

    private static readonly string[] ForwardedRequestHeaders = { "content-type", "accept-language", "if-none-match" };
    private static readonly string[] ReturnedHeaders = { "content-type", "cache-control", "etag", "location", "content-disposition" };

    private readonly Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> _send;
    private readonly string _baseUrl;

    /// <param name="send">How a request reaches Kestrel; tests replace it to see whether Kestrel was called at all.</param>
    public TunnelReplay(string baseUrl, Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> send)
    {
        _baseUrl = baseUrl.TrimEnd('/');
        _send = send;
    }

    /// <summary>
    /// The client that reaches Kestrel. It never follows a redirect (a 302 must go back to the browser, because the VPS
    /// decides what a visitor may see) and keeps no cookies, so nothing leaks from one visitor to the next.
    /// </summary>
    public static HttpClient CreateLoopbackClient() =>
        new(new SocketsHttpHandler { AllowAutoRedirect = false, UseCookies = false }) { Timeout = System.Threading.Timeout.InfiniteTimeSpan };

    public static TunnelReplay ForPort(int port, HttpClient client) =>
        new($"http://127.0.0.1:{port}", (message, ct) => client.SendAsync(message, HttpCompletionOption.ResponseHeadersRead, ct));

    public async Task<Res> HandleAsync(Req req, CancellationToken ct)
    {
        if (!VpsProtocol.Allowed(req.Path)) return Text(req.Id, 404, "not found");
        if (req.Body is { Length: > VpsProtocol.MaxBodyBytes }) return Text(req.Id, 413, "too large");
        if (!TryMethod(req.Method, out var method)) return Text(req.Id, 405, "method not allowed");

        var query = string.IsNullOrEmpty(req.Query) ? "" : "?" + req.Query.TrimStart('?');
        using var message = new HttpRequestMessage(method, _baseUrl + req.Path + query);
        message.Headers.TryAddWithoutValidation(TunnelGate.TunnelHeader, TunnelGate.Secret);
        message.Headers.TryAddWithoutValidation(TunnelGate.IdentityHeader, TunnelGate.EncodeIdentity(req.Identity ?? new TunnelIdentity("anon")));

        if (req.Body is { Length: > 0 })
        {
            message.Content = new ByteArrayContent(req.Body);
        }
        foreach (var (name, value) in req.Headers ?? new())
        {
            if (!ForwardedRequestHeaders.Contains(name.ToLowerInvariant())) continue;
            if (name.Equals("content-type", StringComparison.OrdinalIgnoreCase))
            {
                if (message.Content is not null && MediaTypeHeaderValue.TryParse(value, out var mt)) message.Content.Headers.ContentType = mt;
            }
            else message.Headers.TryAddWithoutValidation(name, value);
        }

        try
        {
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
            timeout.CancelAfter(Timeout);
            using var response = await _send(message, timeout.Token);

            using var buffer = new MemoryStream();
            await using (var stream = await response.Content.ReadAsStreamAsync(timeout.Token))
            {
                var chunk = new byte[16 * 1024];
                int read;
                while ((read = await stream.ReadAsync(chunk, timeout.Token)) > 0)
                {
                    if (buffer.Length + read > VpsProtocol.MaxBodyBytes) return Text(req.Id, 502, "response too large");
                    buffer.Write(chunk, 0, read);
                }
            }

            var headers = new Dictionary<string, string>();
            foreach (var name in ReturnedHeaders)
            {
                if (response.Content.Headers.TryGetValues(name, out var v1) || response.Headers.TryGetValues(name, out v1))
                    headers[name] = string.Join(", ", v1);
            }
            return new Res(req.Id, (int)response.StatusCode, headers, buffer.ToArray());
        }
        catch (Exception e) when (e is HttpRequestException or TaskCanceledException or OperationCanceledException)
        {
            if (ct.IsCancellationRequested) throw;
            return Text(req.Id, 504, "service did not answer");
        }
    }

    private static bool TryMethod(string? name, out HttpMethod method)
    {
        method = HttpMethod.Get;
        switch ((name ?? "").ToUpperInvariant())
        {
            case "GET": method = HttpMethod.Get; return true;
            case "POST": method = HttpMethod.Post; return true;
            case "PUT": method = HttpMethod.Put; return true;
            case "DELETE": method = HttpMethod.Delete; return true;
            case "HEAD": method = HttpMethod.Head; return true;
            default: return false;
        }
    }

    private static Res Text(string id, int status, string body) =>
        new(id, status, new Dictionary<string, string> { ["content-type"] = "text/plain; charset=utf-8" },
            System.Text.Encoding.UTF8.GetBytes(body));
}
