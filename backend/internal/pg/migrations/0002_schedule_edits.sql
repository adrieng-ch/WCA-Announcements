-- Mid-competition schedule edits: a delegate reorders rounds / adds or removes
-- groups or rounds in the WCA schedule editor, and we reconcile the change
-- into the live DB (POST /api/reconcile) without wiping actual-time state.
--
-- in_schedule = false marks an activity that has already run (status done or
-- current) but was since removed from the schedule. It stays for the report;
-- pending activities that are removed are deleted outright.
ALTER TABLE activities ADD COLUMN IF NOT EXISTS in_schedule BOOLEAN NOT NULL DEFAULT true;

-- Manual time adjustment logs an 'adjust' action.
ALTER TABLE announcements DROP CONSTRAINT IF EXISTS announcements_action_check;
ALTER TABLE announcements ADD CONSTRAINT announcements_action_check
    CHECK (action IN ('advance', 'finish', 'revert', 'adjust'));
