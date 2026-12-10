using System.Globalization;
using Microsoft.Data.Sqlite;
using ParentalControl.Core.Models;

namespace ParentalControl.Core.Data;

public static class UsageRepository
{
    public static UsageRecord? GetUsage(int userId, DateOnly date)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "SELECT user_id, date, minutes_used, bonus_minutes, schedule_end_extended FROM usage WHERE user_id = @userId AND date = @date";
        cmd.Parameters.AddWithValue("@userId", userId);
        cmd.Parameters.AddWithValue("@date", date.ToString("yyyy-MM-dd"));

        using var reader = cmd.ExecuteReader();
        if (!reader.Read()) return null;

        return ReadUsageRecord(reader);
    }

    public static void AddMinutes(int userId, DateOnly date, int minutes)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            INSERT INTO usage (user_id, date, minutes_used, bonus_minutes)
            VALUES (@userId, @date, @minutes, 0)
            ON CONFLICT(user_id, date) DO UPDATE SET
                minutes_used = minutes_used + @minutes
            """;
        cmd.Parameters.AddWithValue("@userId", userId);
        cmd.Parameters.AddWithValue("@date", date.ToString("yyyy-MM-dd"));
        cmd.Parameters.AddWithValue("@minutes", minutes);
        cmd.ExecuteNonQuery();
    }

    public static void AddBonusMinutes(int userId, DateOnly date, int minutes)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            INSERT INTO usage (user_id, date, minutes_used, bonus_minutes)
            VALUES (@userId, @date, 0, @minutes)
            ON CONFLICT(user_id, date) DO UPDATE SET
                bonus_minutes = bonus_minutes + @minutes
            """;
        cmd.Parameters.AddWithValue("@userId", userId);
        cmd.Parameters.AddWithValue("@date", date.ToString("yyyy-MM-dd"));
        cmd.Parameters.AddWithValue("@minutes", minutes);
        cmd.ExecuteNonQuery();
    }

    /// <summary>Sets today's bonus and window extension, leaving minutes_used untouched.</summary>
    public static void SetBonusAndExtension(int userId, DateOnly date, int bonusMinutes, TimeOnly? scheduleEndExtended)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            INSERT INTO usage (user_id, date, minutes_used, bonus_minutes, schedule_end_extended)
            VALUES (@userId, @date, 0, @bonus, @ext)
            ON CONFLICT(user_id, date) DO UPDATE SET
                bonus_minutes = @bonus,
                schedule_end_extended = @ext
            """;
        cmd.Parameters.AddWithValue("@userId", userId);
        cmd.Parameters.AddWithValue("@date", date.ToString("yyyy-MM-dd"));
        cmd.Parameters.AddWithValue("@bonus", bonusMinutes);
        cmd.Parameters.AddWithValue("@ext", scheduleEndExtended is { } e ? e.ToString("HH:mm", CultureInfo.InvariantCulture) : DBNull.Value);
        cmd.ExecuteNonQuery();
    }

    /// <summary>
    /// Drops today's bonus window extension. Called when the schedule for today is edited, so a parent's
    /// later cut-off wins over an earlier grant.
    /// </summary>
    public static void ClearTodayExtension(int userId)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "UPDATE usage SET schedule_end_extended = NULL WHERE user_id = @userId AND date = @date";
        cmd.Parameters.AddWithValue("@userId", userId);
        cmd.Parameters.AddWithValue("@date", DateOnly.FromDateTime(DateTime.Now).ToString("yyyy-MM-dd"));
        cmd.ExecuteNonQuery();
    }

    public static void SetUsage(int userId, DateOnly date, int minutes)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            INSERT INTO usage (user_id, date, minutes_used, bonus_minutes)
            VALUES (@userId, @date, @minutes, 0)
            ON CONFLICT(user_id, date) DO UPDATE SET
                minutes_used = @minutes
            """;
        cmd.Parameters.AddWithValue("@userId", userId);
        cmd.Parameters.AddWithValue("@date", date.ToString("yyyy-MM-dd"));
        cmd.Parameters.AddWithValue("@minutes", minutes);
        cmd.ExecuteNonQuery();
    }

    public static List<UsageRecord> GetUsageRange(int userId, DateOnly from, DateOnly to)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            SELECT user_id, date, minutes_used, bonus_minutes, schedule_end_extended FROM usage
            WHERE user_id = @userId AND date >= @from AND date <= @to
            ORDER BY date
            """;
        cmd.Parameters.AddWithValue("@userId", userId);
        cmd.Parameters.AddWithValue("@from", from.ToString("yyyy-MM-dd"));
        cmd.Parameters.AddWithValue("@to", to.ToString("yyyy-MM-dd"));

        var records = new List<UsageRecord>();
        using var reader = cmd.ExecuteReader();
        while (reader.Read())
        {
            records.Add(ReadUsageRecord(reader));
        }
        return records;
    }

    public static int DeleteOlderThan(DateOnly cutoff)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "DELETE FROM usage WHERE date < @cutoff";
        cmd.Parameters.AddWithValue("@cutoff", cutoff.ToString("yyyy-MM-dd"));
        return cmd.ExecuteNonQuery();
    }

    private static UsageRecord ReadUsageRecord(SqliteDataReader reader)
    {
        return new UsageRecord
        {
            UserId = reader.GetInt32(0),
            Date = DateOnly.Parse(reader.GetString(1)),
            MinutesUsed = reader.GetInt32(2),
            BonusMinutes = reader.FieldCount > 3 && !reader.IsDBNull(3) ? reader.GetInt32(3) : 0,
            ScheduleEndExtended = reader.FieldCount > 4 && !reader.IsDBNull(4) && TimeOnly.TryParseExact(reader.GetString(4), "HH:mm", CultureInfo.InvariantCulture, DateTimeStyles.None, out var ext) ? ext : null
        };
    }
}
