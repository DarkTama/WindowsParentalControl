using System.Net;
using System.Net.Sockets;
using System.Runtime.InteropServices;

namespace ParentalControl.Core.Platform;

/// <summary>
/// Who owns the other end of a loopback connection: client port, then the process that holds it, then the Windows
/// session of that process, then the user signed in there. This is how the service knows which child is calling,
/// instead of trusting a name in the request.
/// </summary>
public static class TcpOwner
{
    private const int AfInet = 2;
    private const int AfInet6 = 23;
    private const int TcpTableOwnerPidAll = 5;
    private const int ErrorInsufficientBuffer = 122;

    [DllImport("iphlpapi.dll", SetLastError = true)]
    private static extern int GetExtendedTcpTable(IntPtr table, ref int size, bool order, int family, int tableClass, int reserved);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool ProcessIdToSessionId(uint processId, out uint sessionId);

    /// <param name="remote">The client's own address and port, as the server sees it as the remote endpoint.</param>
    public static (int sessionId, string sid)? GetSessionAndSid(IPEndPoint remote)
    {
        if (OwnerPid(remote) is not { } pid) return null;
        if (!ProcessIdToSessionId(pid, out var session)) return null;
        var sid = SessionManager.GetSessionUserSid((int)session);
        return string.IsNullOrEmpty(sid) ? null : ((int)session, sid);
    }

    /// <summary>The process that owns the local end of this connection, or null when no such connection is open.</summary>
    public static uint? OwnerPid(IPEndPoint endpoint)
    {
        var address = endpoint.Address.IsIPv4MappedToIPv6 ? endpoint.Address.MapToIPv4() : endpoint.Address;
        var v4 = address.AddressFamily == AddressFamily.InterNetwork;
        var rowSize = v4 ? 24 : 56;

        var size = 0;
        var family = v4 ? AfInet : AfInet6;
        var buffer = IntPtr.Zero;
        try
        {
            // The table changes between the size query and the read: retry a few times.
            for (var attempt = 0; attempt < 5; attempt++)
            {
                var rc = GetExtendedTcpTable(buffer, ref size, false, family, TcpTableOwnerPidAll, 0);
                if (rc == 0) break;
                if (rc != ErrorInsufficientBuffer) return null;
                if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
                buffer = Marshal.AllocHGlobal(size);
                rc = GetExtendedTcpTable(buffer, ref size, false, family, TcpTableOwnerPidAll, 0);
                if (rc == 0) break;
                if (rc != ErrorInsufficientBuffer) return null;
            }
            if (buffer == IntPtr.Zero) return null;

            var count = Marshal.ReadInt32(buffer);
            var wanted = address.GetAddressBytes();
            for (var i = 0; i < count; i++)
            {
                var row = buffer + 4 + i * rowSize;
                // v4: state, local addr, local port, remote addr, remote port, pid
                // v6: local addr(16), scope, port, remote addr(16), scope, port, state, pid
                var addressBytes = new byte[wanted.Length];
                Marshal.Copy(row + (v4 ? 4 : 0), addressBytes, 0, wanted.Length);
                var portOffset = v4 ? 8 : 20;
                var port = SwapPort(Marshal.ReadInt32(row + portOffset));
                if (port != endpoint.Port || !addressBytes.AsSpan().SequenceEqual(wanted)) continue;
                return (uint)Marshal.ReadInt32(row + (v4 ? 20 : 52));
            }
            return null;
        }
        finally
        {
            if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
        }
    }

    // The port sits in the low 16 bits in network byte order.
    private static int SwapPort(int raw) => ((raw & 0xFF) << 8) | ((raw >> 8) & 0xFF);
}
