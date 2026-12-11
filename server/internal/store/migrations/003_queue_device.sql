-- The device that made a queued ask, so a revoke before delivery drops it.
ALTER TABLE queue ADD COLUMN device_id TEXT NOT NULL DEFAULT '';
