-- "Clear" on a manual countdown only hides it: timer_started_at is kept so
-- an accidental clear can be resumed as if it had never been cleared.
ALTER TABLE activities ADD COLUMN IF NOT EXISTS timer_hidden BOOLEAN NOT NULL DEFAULT false;
