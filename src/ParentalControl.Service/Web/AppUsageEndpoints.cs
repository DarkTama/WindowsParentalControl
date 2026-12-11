using System.Globalization;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Data;

namespace ParentalControl.Service.Web;

public static class AppUsageEndpoints
{
    /// <summary>Frequently used apps of one child, for the activity tab.</summary>
    public static void MapAppUsageEndpoints(this WebApplication app, Func<HttpContext, bool> checkAuth)
    {
        app.MapGet("/api/admin/apps", (HttpContext ctx) =>
        {
            if (!checkAuth(ctx)) return Results.Unauthorized();

            if (!int.TryParse(ctx.Request.Query["userId"].ToString(), NumberStyles.None, CultureInfo.InvariantCulture, out var userId) || userId <= 0)
            {
                return Results.BadRequest(new { error = "Invalid userId" });
            }

            var today = DateOnly.FromDateTime(DateTime.Now);
            var apps = AppUsageRepository.GetRanking(userId, today).Select(a => new
            {
                processName = a.ProcessName,
                windowTitle = a.WindowTitle,
                minutes7 = a.Minutes7,
                minutes30 = a.Minutes30,
                lastUsed = a.LastUsed.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture)
            }).ToList();

            return Results.Ok(new { apps });
        });
    }
}
