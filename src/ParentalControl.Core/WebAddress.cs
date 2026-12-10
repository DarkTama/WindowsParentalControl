using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;

namespace ParentalControl.Core;

public sealed record NetworkCandidate(string Address, bool HasGateway, bool IsVirtual);

/// <summary>Where the web dashboard listens and how another device reaches it.</summary>
public static class WebAddress
{
    private const int DefaultPort = 5050;

    private static readonly string[] VirtualHints =
        ["virtual", "hyper-v", "vethernet", "vmware", "virtualbox", "wsl", "vpn", "tap-", "wintun", "wireguard", "tailscale", "zerotier"];

    public static int Port(string? envValue) =>
        int.TryParse(envValue, out var port) && port is >= 1 and <= 65535 ? port : DefaultPort;

    /// <summary>The IPv4 address a phone is most likely to reach, or null when there is no network.</summary>
    public static string? PickLanAddress(IEnumerable<NetworkCandidate> candidates) =>
        candidates
            .Where(c => IPAddress.TryParse(c.Address, out var ip)
                && ip.AddressFamily == AddressFamily.InterNetwork
                && !IPAddress.IsLoopback(ip)
                && !c.Address.StartsWith("169.254.", StringComparison.Ordinal))
            .OrderBy(c => (c.HasGateway, c.IsVirtual) switch
            {
                (true, false) => 0,
                (false, false) => 1,
                (true, true) => 2,
                _ => 3
            })
            .Select(c => c.Address)
            .FirstOrDefault();

    public static IEnumerable<NetworkCandidate> Detect()
    {
        foreach (var nic in NetworkInterface.GetAllNetworkInterfaces())
        {
            if (nic.OperationalStatus != OperationalStatus.Up) continue;

            var properties = nic.GetIPProperties();
            var hasGateway = properties.GatewayAddresses.Any(g =>
                g.Address.AddressFamily == AddressFamily.InterNetwork && !g.Address.Equals(IPAddress.Any));
            var name = $"{nic.Name} {nic.Description}";
            var isVirtual = nic.NetworkInterfaceType == NetworkInterfaceType.Tunnel
                || VirtualHints.Any(h => name.Contains(h, StringComparison.OrdinalIgnoreCase));

            foreach (var address in properties.UnicastAddresses)
                if (address.Address.AddressFamily == AddressFamily.InterNetwork)
                    yield return new NetworkCandidate(address.Address.ToString(), hasGateway, isVirtual);
        }
    }

    public static string AdminUrl(string host, int port) => $"http://{host}:{port}/admin";
}
