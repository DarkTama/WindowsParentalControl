using System.Security.Cryptography;
using System.Text;
using ParentalControl.Core.Data;

namespace ParentalControl.Core.Vps;

/// <summary>The PC's tunnel secret, protected with DPAPI (machine scope) before it reaches the database.</summary>
public static class VpsSecretStore
{
    private static readonly byte[] Entropy = Encoding.UTF8.GetBytes("ParentalControl.Vps.v1");

    public static void Save(string secret)
    {
        var blob = ProtectedData.Protect(Encoding.UTF8.GetBytes(secret), Entropy, DataProtectionScope.LocalMachine);
        SettingsRepository.Set(SettingsRepository.KeyVpsSecret, Convert.ToBase64String(blob));
    }

    /// <summary>The secret, or null when none is stored or it cannot be decrypted.</summary>
    public static string? Load()
    {
        var stored = SettingsRepository.Get(SettingsRepository.KeyVpsSecret, "");
        if (stored.Length == 0) return null;
        try
        {
            var plain = ProtectedData.Unprotect(Convert.FromBase64String(stored), Entropy, DataProtectionScope.LocalMachine);
            return Encoding.UTF8.GetString(plain);
        }
        catch (Exception e) when (e is CryptographicException or FormatException)
        {
            return null;
        }
    }

    public static void Clear() => SettingsRepository.Set(SettingsRepository.KeyVpsSecret, "");
}
