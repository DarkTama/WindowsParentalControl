using System.Diagnostics;
using System.ServiceProcess;

namespace ParentalControl.Admin.Services;

public enum ServiceState { Running, Console, Stopped }

public static class ServiceMonitor
{
    private const string ServiceName = "ParentalControl.Service";

    public static ServiceState Check()
    {
        try
        {
            using var service = new ServiceController(ServiceName);
            if (service.Status == ServiceControllerStatus.Running) return ServiceState.Running;
        }
        catch
        {
            // Not registered in the Service Control Manager (console / dev mode)
        }

        try
        {
            var processes = Process.GetProcessesByName(ServiceName);
            foreach (var process in processes) process.Dispose();
            if (processes.Length > 0) return ServiceState.Console;
        }
        catch
        {
        }

        return ServiceState.Stopped;
    }
}
