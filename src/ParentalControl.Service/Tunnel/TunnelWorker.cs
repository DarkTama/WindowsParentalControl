using Microsoft.Extensions.Hosting;

namespace ParentalControl.Service.Tunnel;

/// <summary>Owns the outbound tunnel to the VPS. Stub: filled in by the tunnel client task.</summary>
public sealed class TunnelWorker : BackgroundService
{
    protected override Task ExecuteAsync(CancellationToken stoppingToken) =>
        Task.Delay(Timeout.Infinite, stoppingToken).ContinueWith(_ => { }, TaskScheduler.Default);
}
