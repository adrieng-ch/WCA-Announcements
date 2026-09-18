-- Manually-started countdown on an activity (e.g. the 60-minute FMC writing
-- time). Set only via the operator console -- never implied by advance/
-- finish. Lives on the activity row so it's automatically gone once the room
-- moves past that activity: no explicit clear-on-advance needed.
ALTER TABLE activities ADD COLUMN IF NOT EXISTS timer_started_at TIMESTAMPTZ;

ALTER TABLE announcements DROP CONSTRAINT IF EXISTS announcements_action_check;
ALTER TABLE announcements ADD CONSTRAINT announcements_action_check
    CHECK (action IN ('advance', 'finish', 'revert', 'adjust', 'timer_start', 'timer_clear'));
