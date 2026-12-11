using ParentalControl.Core.Data;
using ParentalControl.Core.Security;

namespace ParentalControl.Core.Setup;

public static class TotpSetup
{
    /// <summary>Stores a pending key only once a code from it passes, so an unscanned key cannot lock the parent out.</summary>
    public static bool TryEnable(string secret, string code)
    {
        if (!TotpService.VerifyCode(secret, code)) return false;

        SettingsRepository.Set(SettingsRepository.KeyTotpSecret, secret.Trim());
        SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "true");
        return true;
    }

    /// <summary>Turns the code off and keeps the key, so turning it on again needs no new scan.</summary>
    public static void Disable() => SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "false");
}
