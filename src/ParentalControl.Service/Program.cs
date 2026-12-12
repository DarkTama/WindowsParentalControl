using Microsoft.Extensions.Hosting.WindowsServices;
using ParentalControl.Service.Web;
using ParentalControl.Core.Services;
using ParentalControl.Core.Data;
using ParentalControl.Core.Logging;
using ParentalControl.Service;

DatabaseManager.Initialize();
// Children must not read the database or the VPS secret. A no-op when PARENTAL_CONTROL_DATA_DIR is set.
ParentalControl.Core.Setup.DataDirAcl.Apply(Path.GetDirectoryName(DatabaseManager.DatabasePath)!);
AdminSessions.PruneExpired();
var logger = LoggingConfig.CreateLogger("Service");
logger.Information("Parental Control Service starting");

var builder = Host.CreateApplicationBuilder(args);

builder.Services.AddSingleton(logger);
builder.Services.AddSingleton<TelegramBotService>();
builder.Services.AddSingleton<SessionTracker>();
builder.Services.AddHostedService<UsageMonitorWorker>();
builder.Services.AddHostedService<TurnWorker>();
builder.Services.AddHostedService<TelegramWorker>();
builder.Services.AddHostedService<ParentalControl.Service.Tunnel.TunnelWorker>();
builder.Services.AddHostedService<ParentalControl.Service.Tunnel.VpsHealthMonitor>();
builder.Services.AddHostedService<WebServerHost>();
if (WindowsServiceHelpers.IsWindowsService())
{
    builder.Services.AddSingleton<IHostLifetime>(sp =>
{
    var env = sp.GetRequiredService<IHostEnvironment>();
    var appLifetime = sp.GetRequiredService<IHostApplicationLifetime>();
    var loggerFactory = sp.GetRequiredService<ILoggerFactory>();
    var hostOptions = sp.GetRequiredService<Microsoft.Extensions.Options.IOptions<HostOptions>>();
    var serviceOptions = sp.GetRequiredService<Microsoft.Extensions.Options.IOptions<WindowsServiceLifetimeOptions>>();
    var sessionTracker = sp.GetRequiredService<SessionTracker>();
    var serilogLogger = sp.GetRequiredService<Serilog.ILogger>();

        return new ParentalControlServiceLifetime(
            env, appLifetime, loggerFactory, hostOptions, serviceOptions, sessionTracker, serilogLogger);
    });
}

var host = builder.Build();

var sessionTracker = host.Services.GetRequiredService<SessionTracker>();
sessionTracker.Initialize();

host.Run();
