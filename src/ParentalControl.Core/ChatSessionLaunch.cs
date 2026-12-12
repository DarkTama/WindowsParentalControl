using System.Diagnostics;
using System.Net;
using System.Net.Http.Json;

namespace ParentalControl.Core;

public enum ChatOpenOutcome { Opened, Offline, Failed }

/// <summary>
/// Pure helper for launching the VPS PC-session URL in Microsoft Edge app mode (<c>--app=&lt;url&gt;</c>)
/// when installed, or falling back to the default browser via <c>UseShellExecute</c>.
/// </summary>
public static class ChatSessionLaunch
{
    private sealed record ChatOpenResponse(string? url, long? expiresAt);

    public static string EdgeCommandLine(string url) => $"--app={url}";

    public static string? FindEdgePath(Func<string, bool>? fileExists = null)
    {
        fileExists ??= File.Exists;
        foreach (var special in new[]
        {
            Environment.SpecialFolder.ProgramFilesX86,
            Environment.SpecialFolder.ProgramFiles,
            Environment.SpecialFolder.LocalApplicationData
        })
        {
            var root = Environment.GetFolderPath(special);
            if (string.IsNullOrEmpty(root)) continue;
            var path = Path.Combine(root, "Microsoft", "Edge", "Application", "msedge.exe");
            if (fileExists(path)) return path;
        }
        var pathEnv = Environment.GetEnvironmentVariable("PATH");
        if (!string.IsNullOrEmpty(pathEnv))
        {
            foreach (var dir in pathEnv.Split(Path.PathSeparator, StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
            {
                var candidate = Path.Combine(dir, "msedge.exe");
                if (fileExists(candidate)) return candidate;
            }
        }
        return null;
    }

    public static ProcessStartInfo ChatStartInfo(string url, Func<string, bool>? fileExists = null)
    {
        var edge = FindEdgePath(fileExists);
        if (!string.IsNullOrEmpty(edge))
        {
            return new ProcessStartInfo(edge)
            {
                Arguments = EdgeCommandLine(url),
                UseShellExecute = false
            };
        }
        return new ProcessStartInfo(url) { UseShellExecute = true };
    }

    public static bool LaunchUrl(string url)
    {
        if (!Uri.TryCreate(url, UriKind.Absolute, out var uri)
            || uri.Scheme is not ("https" or "http")
            || url.Any(char.IsWhiteSpace)
            || url.Contains('"'))
            return false;
        try
        {
            Process.Start(ChatStartInfo(url));
            return true;
        }
        catch
        {
            return false;
        }
    }

    public static async Task<ChatOpenOutcome> OpenAsync(HttpClient http, string endpointUrl, string to, Func<string, bool>? launch = null)
    {
        launch ??= LaunchUrl;
        try
        {
            using var response = await http.PostAsJsonAsync(endpointUrl, new { to });
            if (response.IsSuccessStatusCode)
            {
                var payload = await response.Content.ReadFromJsonAsync<ChatOpenResponse>();
                if (!string.IsNullOrWhiteSpace(payload?.url) && launch(payload.url))
                    return ChatOpenOutcome.Opened;
                return ChatOpenOutcome.Failed;
            }
            if (response.StatusCode == HttpStatusCode.ServiceUnavailable)
                return ChatOpenOutcome.Offline;
            return ChatOpenOutcome.Failed;
        }
        catch
        {
            return ChatOpenOutcome.Offline;
        }
    }
}
