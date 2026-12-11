-- Task 5: a link token remembers whether the PC asked for admin approval
-- (setting link_requires_approval) so redeeming it creates a pending device.
ALTER TABLE link_tokens ADD COLUMN require_approval INTEGER NOT NULL DEFAULT 0;
