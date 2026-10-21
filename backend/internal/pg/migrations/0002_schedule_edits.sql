-- Mid-competition schedule edits: a delegate reorders rounds / adds or removes
-- groups or rounds in the WCA schedule editor, and we reconcile the change
-- into the live DB (POST /api/reconcile) without wiping actual-time state.
--
-- in_schedule = false marks an activity that has already run (status done or
-- current) but was since removed from the schedule. It stays for the report;
-- pending activities that are removed are deleted outright.
ALTER TABLE activities ADD COLUMN IF NOT EXISTS in_schedule BOOLEAN NOT NULL DEFAULT true;

-- The operator log's allowed actions. Migrations re-run on every boot (no
-- tracking table -- see pg.go's Migrate), so this is the ONE place the
-- constraint is defined, always with the CURRENT full set: a later
-- migration re-adding it would have this one narrow it back down first on
-- the next boot, and ADD CONSTRAINT fails the moment a row using a newer
-- value exists (the API then refuses to start). New action -> add it HERE;
-- pg's TestActionConstraint enforces both.
--   resolve/unresolve: the post-comp cleanup's "mark resolved" / "reopen".
ALTER TABLE announcements DROP CONSTRAINT IF EXISTS announcements_action_check;
ALTER TABLE announcements ADD CONSTRAINT announcements_action_check
    CHECK (action IN ('advance', 'finish', 'revert', 'adjust', 'timer_start', 'timer_clear', 'timer_resume', 'resolve', 'unresolve'));
