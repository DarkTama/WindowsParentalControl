using Microsoft.Extensions.DependencyInjection;
using ParentalControl.Core.Services;
using ParentalControl.Service.Web;

namespace ParentalControl.Service;

/// <summary>The service's DI registrations, shared by Program.cs and the test that validates them.</summary>
public static class ServiceRegistration
{
    public static IServiceCollection AddParentalControl(this IServiceCollection services, Serilog.ILogger logger)
    {
        services.AddSingleton(logger);
        services.AddSingleton<TelegramBotService>();
        services.AddSingleton<SessionTracker>();
        services.AddHostedService<UsageMonitorWorker>();
        services.AddHostedService<TurnWorker>();
        services.AddHostedService<TelegramWorker>();
        services.AddHostedService<ParentalControl.Service.Tunnel.TunnelWorker>();
        // Factory: the monitor also has a test constructor, and the default activator refuses two candidates.
        services.AddHostedService(sp => new ParentalControl.Service.Tunnel.VpsHealthMonitor(
            sp.GetRequiredService<TelegramBotService>(), sp.GetRequiredService<Serilog.ILogger>()));
        services.AddHostedService<WebServerHost>();
        return services;
    }
}
