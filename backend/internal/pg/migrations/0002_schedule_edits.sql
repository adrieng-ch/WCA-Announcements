-- Mid-competition schedule edits: a delegate reorders rounds / adds or removes
-- groups or rounds in the WCA schedule editor, and we reconcile the change
-- into the live DB (POST /api/reconcile) without wiping actual-time state.
--
-- in_schedule = false marks an activity that has already run (status done or
-- current) but was since removed from the schedule. It stays for the report;
-- pending activities that are removed are deleted outright.
ALTER TABLE activities ADD COLUMN IF NOT EXISTS in_schedule BOOLEAN NOT NULL DEFAULT true;

-- Manual time adjustment logs an 'adjust' action. Migrations re-run on every
-- boot (no tracking table -- see pg.go's Migrate), so this constraint must
-- always list the CURRENT full set of actions, not just what this migration
-- adds: 0004 runs its own DROP+ADD right after this one on every boot, and
-- if this one narrowed the constraint back down first, ADD CONSTRAINT would
-- fail the moment a row using a value from 0004 (or later) actually exists.
ALTER TABLE announcements DROP CONSTRAINT IF EXISTS announcements_action_check;
ALTER TABLE announcements ADD CONSTRAINT announcements_action_check
    CHECK (action IN ('advance', 'finish', 'revert', 'adjust', 'timer_start', 'timer_clear', 'timer_resume'));
