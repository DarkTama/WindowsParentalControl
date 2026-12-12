using System.Diagnostics;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Core.Setup;
using ParentalControl.Core.Vps;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;

namespace ParentalControl.Tests.Phase5;

/// <summary>The admin's own name: stored once, validated, sent to the VPS and used in the texts the child reads.</summary>
internal static class AdminNameChecks
{
    private sealed class FakeRpc : ITunnelRpc
    {
        public bool Connected => true;
        public List<(string Op, JsonElement Args)> Calls { get; } = [];

        public Task<JsonElement?> CallAsync(string op, object? args, CancellationToken ct)
        {
            Calls.Add((op, JsonSerializer.SerializeToElement(args, VpsProtocol.Json)));
            return Task.FromResult<JsonElement?>(null);
        }
    }

    private static bool Apply(string json, out string error)
    {
        using var doc = JsonDocument.Parse(json);
        return SettingsInput.TryApply(doc.RootElement, out error);
    }

    public static void Run()
    {
        var before = SettingsRepository.Get(SettingsRepository.KeyAdminDisplayName);
        try
        {
            SettingsRepository.Set(SettingsRepository.KeyAdminDisplayName, "");
            Debug.Assert(SettingsRepository.GetAdminName() == "admin", "No name stored: the plain word");
            Debug.Assert(SettingsRepository.GetAdminName("Admin") == "Admin");

            // The first run stores the detected name; a later run keeps what is there.
            Debug.Assert(SettingsRepository.SeedAdminName("  Eka  "), "The first name is stored");
            Debug.Assert(SettingsRepository.GetAdminName() == "Eka", "Stored trimmed");
            Debug.Assert(!SettingsRepository.SeedAdminName("Budi"), "A stored name is not overwritten");
            Debug.Assert(SettingsRepository.GetAdminName() == "Eka");
            Debug.Assert(AdminNameDetector.Detect().Length is >= 1 and <= 40, "Detection always gives a usable name");

            // Saving checks the name before anything is written.
            Debug.Assert(Apply("""{"adminName":"  Papa Eka "}""", out _), "A good name is accepted");
            Debug.Assert(SettingsRepository.GetAdminName() == "Papa Eka", "Saved trimmed");
            foreach (var bad in new[] { """{"adminName":""}""", """{"adminName":"   "}""", """{"adminName":5}""",
                         """{"adminName":"a\u0007b"}""", $$"""{"adminName":"{{new string('x', 41)}}"}""" })
            {
                Debug.Assert(!Apply(bad, out var error) && error.Length > 0, "Refused: " + bad);
            }
            Debug.Assert(SettingsRepository.GetAdminName() == "Papa Eka", "A refused name changes nothing");
            Debug.Assert(Apply($$"""{"adminName":"{{new string('x', 40)}}"}""", out _), "40 characters is the limit");

            // The name reaches the VPS with the other settings.
            Debug.Assert(Apply("""{"adminName":"Papa Eka"}""", out _));
            var rpc = new FakeRpc();
            WebServerHost.ForwardChatSettingsAsync(rpc).GetAwaiter().GetResult();
            var sent = rpc.Calls.Single(c => c.Op == "fam.settings.set").Args;
            Debug.Assert(sent.GetProperty("adminName").GetString() == "Papa Eka", "fam.settings.set carries adminName");
            SettingsRepository.Set(SettingsRepository.KeyAdminDisplayName, "");
            rpc.Calls.Clear();
            WebServerHost.ForwardChatSettingsAsync(rpc).GetAwaiter().GetResult();
            Debug.Assert(rpc.Calls.Single().Args.GetProperty("adminName").GetString() == "Admin", "No name yet: \"Admin\"");

            // The texts the child reads name the admin.
            SettingsRepository.Set(SettingsRepository.KeyAdminDisplayName, "Papa Eka");
            Debug.Assert(PopupText.DeclineReason("id", 0).Contains("Papa Eka"), "Decline text names the admin");
            Debug.Assert(PopupText.DeclineReason("en", 0).Contains("Papa Eka"));
            Debug.Assert(!PopupText.ExtraTimeApproved("en", 15, "").Contains("parent", StringComparison.OrdinalIgnoreCase));
            Debug.Assert(PopupText.ExtraTimeApproved("en", 15, "").Contains("Papa Eka"));
        }
        finally
        {
            SettingsRepository.Set(SettingsRepository.KeyAdminDisplayName, before);
        }
        Console.WriteLine("AdminNameChecks passed");
    }
}
