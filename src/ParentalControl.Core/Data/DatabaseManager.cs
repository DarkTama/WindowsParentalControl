using System.Security.AccessControl;
using System.Security.Principal;
using Microsoft.Data.Sqlite;

namespace ParentalControl.Core.Data;

public static class DatabaseManager
{
    private static string DataDirectory => Environment.GetEnvironmentVariable("PARENTAL_CONTROL_DATA_DIR") ?? @"C:\ProgramData\ParentalControl";
    private const string DatabaseFileName = "data.db";
    public const int RetentionDays = 30;
    public const int CapturesRetentionDays = 7;
    public const long MaxCapturesStorageBytes = 500L * 1024 * 1024; // 500 MB

    public static string DatabasePath => Path.Combine(DataDirectory, DatabaseFileName);
    public static string CapturesDirectory => Path.Combine(DataDirectory, "captures");

    public static string ConnectionString => $"Data Source={DatabasePath}";

    public static void Initialize()
    {
        var dirInfo = new DirectoryInfo(DataDirectory);
        if (!dirInfo.Exists)
        {
            Directory.CreateDirectory(DataDirectory);
            if (string.IsNullOrEmpty(Environment.GetEnvironmentVariable("PARENTAL_CONTROL_DATA_DIR")))
            {
                try
                {
                    var security = dirInfo.GetAccessControl();
                    security.SetAccessRuleProtection(true, false);
                    security.AddAccessRule(new FileSystemAccessRule(
                        new SecurityIdentifier(WellKnownSidType.LocalSystemSid, null),
                        FileSystemRights.FullControl,
                        InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit,
                        PropagationFlags.None,
                        AccessControlType.Allow));
                    security.AddAccessRule(new FileSystemAccessRule(
                        new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null),
                        FileSystemRights.FullControl,
                        InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit,
                        PropagationFlags.None,
                        AccessControlType.Allow));
                    dirInfo.SetAccessControl(security);
                }
                catch
                {
                    // Best-effort ACL for environments without elevation
                }
            }
        }

        if (!Directory.Exists(CapturesDirectory))
        {
            Directory.CreateDirectory(CapturesDirectory);
        }

        using var connection = CreateConnection();

        using var pragmaCmd = connection.CreateCommand();
        pragmaCmd.CommandText = "PRAGMA journal_mode=WAL;";
        pragmaCmd.ExecuteNonQuery();

        using var schemaCmd = connection.CreateCommand();
        schemaCmd.CommandText = """
            CREATE TABLE IF NOT EXISTS users (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                sid TEXT NOT NULL UNIQUE,
                username TEXT NOT NULL,
                is_restricted INTEGER NOT NULL DEFAULT 0
            );

            CREATE TABLE IF NOT EXISTS limits (
                user_id INTEGER PRIMARY KEY,
                daily_minutes INTEGER NOT NULL DEFAULT 120,
                schedule_start TEXT NOT NULL DEFAULT '08:00',
                schedule_end TEXT NOT NULL DEFAULT '22:00',
                FOREIGN KEY (user_id) REFERENCES users(id)
            );

            CREATE TABLE IF NOT EXISTS usage (
                user_id INTEGER NOT NULL,
                date TEXT NOT NULL,
                minutes_used INTEGER NOT NULL DEFAULT 0,
                bonus_minutes INTEGER NOT NULL DEFAULT 0,
                schedule_end_extended TEXT,
                PRIMARY KEY (user_id, date),
                FOREIGN KEY (user_id) REFERENCES users(id)
            );

            CREATE TABLE IF NOT EXISTS schedule_days (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                user_id INTEGER NOT NULL,
                day_of_week INTEGER NOT NULL,
                daily_minutes INTEGER NOT NULL DEFAULT 120,
                schedule_start TEXT NOT NULL DEFAULT '08:00',
                schedule_end TEXT NOT NULL DEFAULT '22:00',
                UNIQUE(user_id, day_of_week),
                FOREIGN KEY (user_id) REFERENCES users(id)
            );

            CREATE TABLE IF NOT EXISTS grace_requests (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                user_id INTEGER NOT NULL,
                date TEXT NOT NULL,
                request_type TEXT NOT NULL DEFAULT 'extension',
                target_date TEXT,
                requested_minutes INTEGER NOT NULL,
                requested_start TEXT,
                requested_end TEXT,
                reason TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL DEFAULT 'PENDING',
                decline_reason TEXT,
                created_at TEXT NOT NULL,
                resolved_at TEXT,
                FOREIGN KEY (user_id) REFERENCES users(id)
            );

            CREATE TABLE IF NOT EXISTS schedule_exceptions (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                user_id INTEGER NOT NULL,
                exception_date TEXT NOT NULL,
                daily_minutes INTEGER NOT NULL,
                schedule_start TEXT NOT NULL,
                schedule_end TEXT NOT NULL,
                created_at TEXT NOT NULL,
                UNIQUE(user_id, exception_date),
                FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
            );

            CREATE TABLE IF NOT EXISTS app_usage (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                user_id INTEGER NOT NULL,
                date TEXT NOT NULL,
                process_name TEXT NOT NULL,
                window_title TEXT NOT NULL DEFAULT '',
                minutes INTEGER NOT NULL DEFAULT 0,
                UNIQUE(user_id, date, process_name),
                FOREIGN KEY (user_id) REFERENCES users(id)
            );

            CREATE TABLE IF NOT EXISTS app_settings (
                key TEXT PRIMARY KEY,
                value TEXT NOT NULL
            );

            CREATE TABLE IF NOT EXISTS app_activity_hourly (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                user_id INTEGER NOT NULL,
                date TEXT NOT NULL,
                hour INTEGER NOT NULL,
                process_name TEXT NOT NULL,
                minutes INTEGER NOT NULL DEFAULT 0,
                UNIQUE(user_id, date, hour, process_name),
                FOREIGN KEY (user_id) REFERENCES users(id)
            );

            CREATE TABLE IF NOT EXISTS events (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                timestamp TEXT NOT NULL,
                user_sid TEXT NOT NULL,
                event_type TEXT NOT NULL,
                details TEXT NOT NULL DEFAULT ''
            );

            CREATE TABLE IF NOT EXISTS screen_captures (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                user_id INTEGER NOT NULL,
                timestamp TEXT NOT NULL,
                file_path TEXT NOT NULL,
                width INTEGER NOT NULL,
                height INTEGER NOT NULL,
                file_size_bytes INTEGER NOT NULL,
                trigger_type TEXT NOT NULL DEFAULT 'MANUAL',
                admin_ip TEXT,
                FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
            );

            CREATE TABLE IF NOT EXISTS pending_telegram_queue (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                notification_type TEXT NOT NULL,
                payload_json TEXT NOT NULL,
                event_time TEXT NOT NULL,
                retry_count INTEGER NOT NULL DEFAULT 0,
                created_at TEXT NOT NULL
            );

            CREATE TABLE IF NOT EXISTS session_prompts (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                user_sid TEXT NOT NULL,
                username TEXT NOT NULL,
                message TEXT NOT NULL,
                urgency TEXT NOT NULL DEFAULT 'NORMAL',
                target_display INTEGER NOT NULL DEFAULT -1,
                custom_options TEXT,
                status TEXT NOT NULL DEFAULT 'PENDING',
                response TEXT,
                response_reason TEXT,
                turnaround_seconds INTEGER NOT NULL DEFAULT 0,
                created_at TEXT NOT NULL,
                answered_at TEXT
            );

            CREATE TABLE IF NOT EXISTS turn_requests (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                requester_id INTEGER NOT NULL,
                holder_id INTEGER NOT NULL,
                status TEXT NOT NULL,
                created_at TEXT NOT NULL,
                answer_by TEXT NOT NULL,
                lock_at TEXT,
                idle_since TEXT,
                resolved_at TEXT,
                decided_by TEXT,
                escalation_reason TEXT,
                decline_reason TEXT,
                notified INTEGER NOT NULL DEFAULT 0,
                warned INTEGER NOT NULL DEFAULT 0,
                FOREIGN KEY (requester_id) REFERENCES users(id) ON DELETE CASCADE,
                FOREIGN KEY (holder_id) REFERENCES users(id) ON DELETE CASCADE
            );

            CREATE TABLE IF NOT EXISTS admin_sessions (
                token_hash TEXT PRIMARY KEY,
                expires_at TEXT,
                remember INTEGER,
                created_at TEXT,
                via TEXT
            );

            CREATE TABLE IF NOT EXISTS applied_queue (
                seq INTEGER PRIMARY KEY,
                applied_at TEXT,
                result TEXT
            );

            CREATE TABLE IF NOT EXISTS child_link_state (
                sid TEXT PRIMARY KEY,
                linked INTEGER NOT NULL DEFAULT 0,
                since TEXT,
                checked_at TEXT
            );

            CREATE INDEX IF NOT EXISTS idx_turn_requests_status ON turn_requests (status);
            CREATE INDEX IF NOT EXISTS idx_events_timestamp ON events (timestamp);
            CREATE INDEX IF NOT EXISTS idx_events_user_timestamp ON events (user_sid, timestamp);
            CREATE INDEX IF NOT EXISTS idx_grace_user_date ON grace_requests (user_id, date);
            CREATE INDEX IF NOT EXISTS idx_app_usage_user_date ON app_usage (user_id, date);
            CREATE INDEX IF NOT EXISTS idx_app_activity_hourly_date ON app_activity_hourly (user_id, date);
            CREATE INDEX IF NOT EXISTS idx_screen_captures_user_time ON screen_captures (user_id, timestamp);
            CREATE INDEX IF NOT EXISTS idx_schedule_exceptions_user_date ON schedule_exceptions (user_id, exception_date);
            CREATE INDEX IF NOT EXISTS idx_pending_telegram_created ON pending_telegram_queue (created_at);
            CREATE INDEX IF NOT EXISTS idx_prompts_user_status ON session_prompts (username, status);
            """;
        schemaCmd.ExecuteNonQuery();

        // Migration: check if bonus_minutes exists in existing usage table
        using var checkColCmd = connection.CreateCommand();
        checkColCmd.CommandText = "SELECT COUNT(*) FROM pragma_table_info('usage') WHERE name = 'bonus_minutes';";
        var count = Convert.ToInt32(checkColCmd.ExecuteScalar());
        if (count == 0)
        {
            using var alterCmd = connection.CreateCommand();
            alterCmd.CommandText = "ALTER TABLE usage ADD COLUMN bonus_minutes INTEGER NOT NULL DEFAULT 0;";
            alterCmd.ExecuteNonQuery();
        }

        // Migration: per-day schedule end extension granted by a bonus
        using var checkExtCmd = connection.CreateCommand();
        checkExtCmd.CommandText = "SELECT COUNT(*) FROM pragma_table_info('usage') WHERE name = 'schedule_end_extended';";
        if (Convert.ToInt32(checkExtCmd.ExecuteScalar()) == 0)
        {
            using var alterExtCmd = connection.CreateCommand();
            alterExtCmd.CommandText = "ALTER TABLE usage ADD COLUMN schedule_end_extended TEXT;";
            alterExtCmd.ExecuteNonQuery();
        }

        // Migration: check if new columns exist in grace_requests table
        var columnsToAdd = new[]
        {
            ("request_type", "ALTER TABLE grace_requests ADD COLUMN request_type TEXT NOT NULL DEFAULT 'extension';"),
            ("target_date", "ALTER TABLE grace_requests ADD COLUMN target_date TEXT;"),
            ("requested_start", "ALTER TABLE grace_requests ADD COLUMN requested_start TEXT;"),
            ("requested_end", "ALTER TABLE grace_requests ADD COLUMN requested_end TEXT;"),
            ("decline_reason", "ALTER TABLE grace_requests ADD COLUMN decline_reason TEXT;")
        };

        foreach (var (colName, alterSql) in columnsToAdd)
        {
            using var checkCol = connection.CreateCommand();
            checkCol.CommandText = $"SELECT COUNT(*) FROM pragma_table_info('grace_requests') WHERE name = '{colName}';";
            if (Convert.ToInt32(checkCol.ExecuteScalar()) == 0)
            {
                using var alter = connection.CreateCommand();
                alter.CommandText = alterSql;
                alter.ExecuteNonQuery();
            }
        }

        // Migration: repair legacy inflated app_activity_hourly and app_usage data (> 60m in 1 hour)
        using var repairCheckCmd = connection.CreateCommand();
        repairCheckCmd.CommandText = "SELECT COUNT(*) FROM app_activity_hourly WHERE minutes > 60;";
        var inflatedCount = Convert.ToInt32(repairCheckCmd.ExecuteScalar());
        if (inflatedCount > 0)
        {
            using var repairTrans = connection.BeginTransaction();
            using var repairCmd = connection.CreateCommand();
            repairCmd.Transaction = repairTrans;
            repairCmd.CommandText = """
                UPDATE app_activity_hourly SET minutes = 60 WHERE minutes > 60;
                UPDATE app_usage
                SET minutes = (
                    SELECT COALESCE(SUM(h.minutes), 0)
                    FROM app_activity_hourly h
                    WHERE h.user_id = app_usage.user_id
                      AND h.date = app_usage.date
                      AND h.process_name = app_usage.process_name
                )
                WHERE EXISTS (
                    SELECT 1 FROM app_activity_hourly h2
                    WHERE h2.user_id = app_usage.user_id
                      AND h2.date = app_usage.date
                      AND h2.process_name = app_usage.process_name
                );
                """;
            repairCmd.ExecuteNonQuery();
            repairTrans.Commit();
        }
    }

    public static SqliteConnection CreateConnection()
    {
        var connection = new SqliteConnection(ConnectionString);
        connection.Open();

        using var pragmaCmd = connection.CreateCommand();
        pragmaCmd.CommandText = "PRAGMA busy_timeout=5000;";
        pragmaCmd.ExecuteNonQuery();

        return connection;
    }
}
