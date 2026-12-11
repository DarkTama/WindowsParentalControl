using System.Net.Http.Json;
using System.Text.Json;
using ParentalControl.Core.Data;

namespace ParentalControl.Core.Vps;

public sealed record PairResult(bool Ok, string? Error);

/// <summary>Pairs this PC with the VPS using the one-time code printed by <c>pcserver pair</c>.</summary>
public static class VpsPairing
{
    public const string InsecureEnv = "PARENTAL_CONTROL_VPS_INSECURE";
    public const string PairPath = "/api/pc/pair";

    /// <summary>https only; plain http is accepted for localhost (development).</summary>
    public static bool TryNormalizeUrl(string? url, out string normalized)
    {
        normalized = "";
        if (!Uri.TryCreate(url?.Trim(), UriKind.Absolute, out var uri)) return false;
        if (uri.UserInfo.Length > 0 || uri.Query.Length > 0 || uri.Fragment.Length > 0) return false;
        var local = IsLocalhost(uri);
        if (uri.Scheme != Uri.UriSchemeHttps && !(local && uri.Scheme == Uri.UriSchemeHttp)) return false;
        normalized = uri.GetLeftPart(UriPartial.Path).TrimEnd('/');
        return true;
    }

    private static bool IsLocalhost(Uri uri) => uri.IsLoopback && uri.Host.Equals("localhost", StringComparison.OrdinalIgnoreCase);

    /// <summary>An HttpClient for this address. Accepts any certificate only for localhost with PARENTAL_CONTROL_VPS_INSECURE=1.</summary>
    public static HttpClient CreateHttpClient(string baseUrl)
    {
        var handler = new HttpClientHandler();
        if (Uri.TryCreate(baseUrl, UriKind.Absolute, out var uri) && IsLocalhost(uri)
            && Environment.GetEnvironmentVariable(InsecureEnv) == "1")
            handler.ServerCertificateCustomValidationCallback = HttpClientHandler.DangerousAcceptAnyServerCertificateValidator;
        return new HttpClient(handler) { Timeout = TimeSpan.FromSeconds(15) };
    }

    // The server answers {"pc_id":..., "pc_secret":...} (Go: tunnel.handlePair).
    private sealed record PairReply(
        [property: System.Text.Json.Serialization.JsonPropertyName("pc_id")] string? PcId,
        [property: System.Text.Json.Serialization.JsonPropertyName("pc_secret")] string? Secret);

    public static async Task<PairResult> PairAsync(HttpClient http, string baseUrl, string code, string pcName, CancellationToken ct)
    {
        if (!TryNormalizeUrl(baseUrl, out var url)) return new PairResult(false, "bad_url");
        if (string.IsNullOrWhiteSpace(code)) return new PairResult(false, "bad_code");
        try
        {
            using var response = await http.PostAsJsonAsync(url + PairPath, new { code = code.Trim(), name = pcName }, ct);
            if ((int)response.StatusCode == 429) return new PairResult(false, "rate_limited");
            if (!response.IsSuccessStatusCode) return new PairResult(false, "rejected");
            var reply = await response.Content.ReadFromJsonAsync<PairReply>(VpsProtocol.Json, ct);
            if (reply is null || string.IsNullOrEmpty(reply.PcId) || string.IsNullOrEmpty(reply.Secret))
                return new PairResult(false, "bad_response");
            VpsSecretStore.Save(reply.Secret);
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, url);
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");
            return new PairResult(true, null);
        }
        catch (Exception e) when (e is HttpRequestException or TaskCanceledException or JsonException)
        {
            return new PairResult(false, "network");
        }
    }

    /// <summary>Forgets the secret on this PC. The VPS still lists the PC until it is revoked there.</summary>
    public static void Disconnect()
    {
        VpsSecretStore.Clear();
        SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "false");
    }
}
