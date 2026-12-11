using ParentalControl.Core.Data;

namespace ParentalControl.Core.Setup;

public sealed record WindowsAccount(string Sid, string Username, bool IsAdmin);

public static class UserSync
{
    /// <summary>Brings the users table in step with Windows: standard accounts are kept, administrators removed.</summary>
    public static void Apply(IEnumerable<WindowsAccount> accounts)
    {
        var list = accounts.ToList();

        foreach (var account in list.Where(a => !a.IsAdmin))
        {
            var existing = UserRepository.GetBySid(account.Sid);
            UserRepository.Upsert(account.Sid, account.Username, existing?.IsRestricted ?? false);
        }

        foreach (var account in list.Where(a => a.IsAdmin))
            UserRepository.DeleteBySid(account.Sid);
    }
}
