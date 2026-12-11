using System.Globalization;
using System.Text.Json;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core;

namespace ParentalControl.Service.Web;

public static class ScheduleEndpoints
{
    private const int MaxRangeDays = 92;

    private sealed record RangeBody(int UserId, string? From, string? To, int DailyMinutes, string? ScheduleStart, string? ScheduleEnd);

    public static void MapScheduleEndpoints(this WebApplication app, Func<HttpContext, bool> checkAuth)
    {
        app.MapPost("/api/admin/schedule-exception/range", async (HttpContext ctx) =>
        {
            if (!checkAuth(ctx)) return Results.Unauthorized();

            RangeBody? body;
            try
            {
                body = await ctx.Request.ReadFromJsonAsync<RangeBody>();
            }
            catch (Exception ex) when (ex is JsonException or InvalidOperationException)
            {
                body = null;
            }
            if (body == null) return Results.BadRequest(new { error = "Permintaan tidak valid." });
            if (UserRepository.GetById(body.UserId) == null) return Results.NotFound(new { error = "User not found" });

            if (!TryDate(body.From, out var from) || !TryDate(body.To, out var to)
                || from < DateOnly.FromDateTime(DateTime.Now) || to < from)
                return ApiError.Result(ErrorCodes.ExceptionBadDate, "Tanggal tidak valid.");
            if (to.DayNumber - from.DayNumber + 1 > MaxRangeDays)
                return ApiError.Result(ErrorCodes.ExceptionRange, $"Rentang paling panjang {MaxRangeDays} hari.");
            if (!TimeInput.TryParse(body.ScheduleStart, out var start) || !TimeInput.TryParse(body.ScheduleEnd, out var end) || start >= end)
                return ApiError.Result(ErrorCodes.ExceptionBadWindow, "Jam batas tidak valid.");
            if (body.DailyMinutes is < 1 or > 1440)
                return ApiError.Result(ErrorCodes.ExceptionBadMinutes, "Menit harian harus antara 1 dan 1440.");

            var days = ScheduleExceptionRepository.UpsertRange(body.UserId, from, to, body.DailyMinutes, start, end);
            return Results.Ok(new { success = true, days });
        });

        app.MapDelete("/api/admin/schedule-exception/range", (HttpContext ctx) =>
        {
            if (!checkAuth(ctx)) return Results.Unauthorized();
            if (!int.TryParse(ctx.Request.Query["userId"], out var userId))
                return Results.BadRequest(new { error = "Invalid userId" });
            if (!TryDate(ctx.Request.Query["from"], out var from) || !TryDate(ctx.Request.Query["to"], out var to) || to < from)
                return ApiError.Result(ErrorCodes.ExceptionBadDate, "Tanggal tidak valid.");

            return Results.Ok(new { success = true, removed = ScheduleExceptionRepository.DeleteRange(userId, from, to) });
        });

        // The other children's weekly windows, for the editor's overlap note. A day without a limit is left out.
        app.MapGet("/api/admin/schedule/siblings", (HttpContext ctx) =>
        {
            if (!checkAuth(ctx)) return Results.Unauthorized();
            if (!int.TryParse(ctx.Request.Query["userId"], out var userId))
                return Results.BadRequest(new { error = "Invalid userId" });

            var siblings = UserRepository.GetAll()
                .Where(u => u.IsRestricted && u.Id != userId)
                .Select(u => new { username = u.Username, days = WeeklyWindows(u.Id) })
                .Where(s => s.days.Count > 0)
                .ToList();

            return Results.Ok(new { siblings });
        });
    }

    private static List<object> WeeklyWindows(int userId)
    {
        var standard = LimitRepository.GetByUserId(userId);
        var custom = ScheduleRepository.GetWeeklySchedule(userId);
        var days = new List<object>();
        foreach (var day in Enum.GetValues<DayOfWeek>())
        {
            var own = custom.FirstOrDefault(d => d.DayOfWeek == day);
            var start = own?.ScheduleStart ?? standard?.ScheduleStart;
            var end = own?.ScheduleEnd ?? standard?.ScheduleEnd;
            if (start is { } s && end is { } e)
                days.Add(new { dayOfWeek = (int)day, scheduleStart = Time(s), scheduleEnd = Time(e) });
        }
        return days;
    }

    private static string Time(TimeOnly time) => time.ToString("HH:mm", CultureInfo.InvariantCulture);

    private static bool TryDate(string? text, out DateOnly date) =>
        DateOnly.TryParseExact(text, "yyyy-MM-dd", CultureInfo.InvariantCulture, DateTimeStyles.None, out date);
}
