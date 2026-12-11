using System.Runtime.InteropServices;
using System.Security.Principal;

namespace ParentalControl.Core.Platform;

public static class SessionManager
{
    public static bool ForceLogoff(int sessionId)
    {
        return NativeMethods.WTSLogoffSession(
            NativeMethods.WTS_CURRENT_SERVER_HANDLE,
            sessionId,
            false);
    }

    public static bool LockSession(int sessionId)
    {
        return NativeMethods.WTSDisconnectSession(
            NativeMethods.WTS_CURRENT_SERVER_HANDLE,
            sessionId,
            false);
    }
    public static int GetActiveConsoleSessionId()
    {
        var id = NativeMethods.WTSGetActiveConsoleSessionId();
        return id == 0xFFFFFFFF ? -1 : (int)id;
    }


    public static string? GetSessionUsername(int sessionId)
    {
        if (!NativeMethods.WTSQuerySessionInformationW(
                NativeMethods.WTS_CURRENT_SERVER_HANDLE,
                sessionId,
                NativeMethods.WTS_INFO_CLASS.WTSUserName,
                out var buffer,
                out _))
        {
            return null;
        }

        try
        {
            var username = Marshal.PtrToStringUni(buffer);
            return string.IsNullOrEmpty(username) ? null : username;
        }
        finally
        {
            NativeMethods.WTSFreeMemory(buffer);
        }
    }

    public static string? GetSessionDomain(int sessionId)
    {
        if (!NativeMethods.WTSQuerySessionInformationW(
                NativeMethods.WTS_CURRENT_SERVER_HANDLE,
                sessionId,
                NativeMethods.WTS_INFO_CLASS.WTSDomainName,
                out var buffer,
                out _))
        {
            return null;
        }

        try
        {
            var domain = Marshal.PtrToStringUni(buffer);
            return string.IsNullOrEmpty(domain) ? null : domain;
        }
        finally
        {
            NativeMethods.WTSFreeMemory(buffer);
        }
    }

    public static string? GetSessionUserSid(int sessionId)
    {
        var username = GetSessionUsername(sessionId);
        if (username is null) return null;

        var domain = GetSessionDomain(sessionId);
        var fullName = string.IsNullOrEmpty(domain) ? username : $"{domain}\\{username}";

        try
        {
            var account = new NTAccount(fullName);
            var sid = (SecurityIdentifier)account.Translate(typeof(SecurityIdentifier));
            return sid.Value;
        }
        catch (IdentityNotMappedException)
        {
            return null;
        }
    }

    /// <summary>
    /// A Win+L lock keeps the session connected, so only the session flags show it (0 locked, 1 unlocked).
    /// Unknown flags fall back to the connect state.
    /// </summary>
    public static bool IsSessionLocked(bool disconnected, int? sessionFlags) => disconnected || sessionFlags == 0;

    public static int? GetSessionFlags(int sessionId)
    {
        if (!NativeMethods.WTSQuerySessionInformationW(
                NativeMethods.WTS_CURRENT_SERVER_HANDLE,
                sessionId,
                NativeMethods.WTS_INFO_CLASS.WTSSessionInfoEx,
                out var buffer,
                out var bytes))
        {
            return null;
        }

        try
        {
            // WTSINFOEXW: Level at 0, then (8-byte aligned) SessionId at 8, SessionState at 12, SessionFlags at 16.
            if (bytes < 20 || Marshal.ReadInt32(buffer, 0) != 1) return null;
            return Marshal.ReadInt32(buffer, 16);
        }
        finally
        {
            NativeMethods.WTSFreeMemory(buffer);
        }
    }

    public static List<(int SessionId, string Username, string? Sid, bool IsLocked)> GetLoggedOnSessions()
    {
        var sessions = new List<(int, string, string?, bool)>();

        if (!NativeMethods.WTSEnumerateSessionsW(
                NativeMethods.WTS_CURRENT_SERVER_HANDLE,
                0,
                1,
                out var pSessionInfo,
                out var count))
        {
            return sessions;
        }

        try
        {
            var structSize = Marshal.SizeOf<NativeMethods.WTS_SESSION_INFO>();
            for (int i = 0; i < count; i++)
            {
                var current = Marshal.PtrToStructure<NativeMethods.WTS_SESSION_INFO>(
                    pSessionInfo + i * structSize);

                if (current.State != NativeMethods.WTS_CONNECTSTATE_CLASS.WTSActive &&
                    current.State != NativeMethods.WTS_CONNECTSTATE_CLASS.WTSDisconnected)
                {
                    continue;
                }

                var username = GetSessionUsername(current.SessionID);
                if (string.IsNullOrEmpty(username))
                    continue;

                var sid = GetSessionUserSid(current.SessionID);
                bool isLocked = IsSessionLocked(
                    current.State == NativeMethods.WTS_CONNECTSTATE_CLASS.WTSDisconnected,
                    GetSessionFlags(current.SessionID));
                sessions.Add((current.SessionID, username, sid, isLocked));
            }
        }
        finally
        {
            NativeMethods.WTSFreeMemory(pSessionInfo);
        }

        return sessions;
    }

    public static List<(int SessionId, string Username, string? Sid)> GetActiveSessions()
    {
        return GetLoggedOnSessions()
            .Where(s => !s.IsLocked)
            .Select(s => (s.SessionId, s.Username, s.Sid))
            .ToList();
    }

    public static bool IsProcessRunningInSession(string processName, int sessionId)
    {
        try
        {
            var procNameWithoutExt = Path.GetFileNameWithoutExtension(processName);
            var processes = System.Diagnostics.Process.GetProcessesByName(procNameWithoutExt);
            foreach (var p in processes)
            {
                try
                {
                    if (p.SessionId == sessionId) return true;
                }
                catch { }
                finally
                {
                    p.Dispose();
                }
            }
        }
        catch { }
        return false;
    }

    public static bool LaunchProcessInSession(int sessionId, string exePath, string? arguments = null)
    {
        if (!File.Exists(exePath))
        {
            return false;
        }

        var hUserToken = IntPtr.Zero;
        var hPrimaryToken = IntPtr.Zero;
        var lpEnvironment = IntPtr.Zero;

        try
        {
            if (!NativeMethods.WTSQueryUserToken((uint)sessionId, out hUserToken))
            {
                return false;
            }

            if (!NativeMethods.DuplicateTokenEx(
                    hUserToken,
                    NativeMethods.MAXIMUM_ALLOWED,
                    IntPtr.Zero,
                    NativeMethods.SecurityImpersonation,
                    NativeMethods.TokenPrimary,
                    out hPrimaryToken))
            {
                return false;
            }

            if (!NativeMethods.CreateEnvironmentBlock(out lpEnvironment, hPrimaryToken, false))
            {
                lpEnvironment = IntPtr.Zero;
            }

            var si = new NativeMethods.STARTUPINFO();
            si.cb = Marshal.SizeOf<NativeMethods.STARTUPINFO>();
            si.lpDesktop = @"winsta0\default";

            var workingDir = Path.GetDirectoryName(exePath);
            var cmdLine = string.IsNullOrEmpty(arguments) ? $"\"{exePath}\"" : $"\"{exePath}\" {arguments}";

            var success = NativeMethods.CreateProcessAsUserW(
                hPrimaryToken,
                null,
                cmdLine,
                IntPtr.Zero,
                IntPtr.Zero,
                false,
                NativeMethods.CREATE_UNICODE_ENVIRONMENT,
                lpEnvironment,
                workingDir,
                ref si,
                out var pi);

            if (success)
            {
                if (pi.hProcess != IntPtr.Zero) NativeMethods.CloseHandle(pi.hProcess);
                if (pi.hThread != IntPtr.Zero) NativeMethods.CloseHandle(pi.hThread);
            }

            return success;
        }
        finally
        {
            if (lpEnvironment != IntPtr.Zero)
                NativeMethods.DestroyEnvironmentBlock(lpEnvironment);
            if (hPrimaryToken != IntPtr.Zero)
                NativeMethods.CloseHandle(hPrimaryToken);
            if (hUserToken != IntPtr.Zero)
                NativeMethods.CloseHandle(hUserToken);
        }
    }
}
