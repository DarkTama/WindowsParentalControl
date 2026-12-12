using System.Diagnostics;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using ParentalControl.Service;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase5;

/// <summary>The service's real DI registrations must resolve: a worker with two usable constructors
/// crashed the installed service at start (1.5.0 build of project 5) while every unit test passed.</summary>
internal static class ServiceDiChecks
{
    public static void Run()
    {
        var services = new ServiceCollection();
        services.AddLogging();
        services.AddParentalControl(new Serilog.LoggerConfiguration().CreateLogger());
        string? error = null;
        try
        {
            // ValidateOnBuild plans every service (constructor choice included) without creating the workers.
            using var sp = services.BuildServiceProvider(new ServiceProviderOptions { ValidateOnBuild = true, ValidateScopes = true });
        }
        catch (Exception e)
        {
            error = e.ToString();
        }
        Debug.Assert(error == null, "Service DI registrations resolve: " + error);
        var hosted = services.Count(d => d.ServiceType == typeof(IHostedService));
        Debug.Assert(hosted == 6, $"Six hosted services registered, got {hosted}");
        var tunnel = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "src/ParentalControl.Service/Tunnel/TunnelWorker.cs"));
        var welcome = tunnel[tunnel.IndexOf("case \"welcome\":", StringComparison.Ordinal)..tunnel.IndexOf("case \"req\":", StringComparison.Ordinal)];
        Debug.Assert(welcome.Contains("ForwardChatSettingsAsync"), "The PC resends the chat switch to the VPS on every welcome");
        Console.WriteLine("✅ Service DI Checks Passed.");
    }
}
