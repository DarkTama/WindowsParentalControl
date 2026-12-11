using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Services;

namespace ParentalControl.Service.Web;

public static class TurnEndpoints
{
    /// <summary>Filled by project 3, task 6.</summary>
    public static void MapTurnEndpoints(this WebApplication app, Func<HttpContext, bool> checkAuth,
        SessionTracker tracker, TelegramBotService telegram, Serilog.ILogger logger)
    {
    }
}
