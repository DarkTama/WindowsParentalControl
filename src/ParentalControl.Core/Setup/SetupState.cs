using ParentalControl.Core.Data;

namespace ParentalControl.Core.Setup;

public static class SetupState
{
    /// <summary>Setup is unfinished without a child or without TOTP: the web panel would be open to the child.</summary>
    public static bool NeedsWizard(int restrictedUsers, bool totpEnabled, string? totpSecret) =>
        restrictedUsers == 0 || !totpEnabled || string.IsNullOrWhiteSpace(totpSecret);

    public static bool NeedsWizard() => NeedsWizard(
        UserRepository.GetAll().Count(u => u.IsRestricted),
        SettingsRepository.Get(SettingsRepository.KeyTotpEnabled, "false") == "true",
        SettingsRepository.Get(SettingsRepository.KeyTotpSecret));
}
