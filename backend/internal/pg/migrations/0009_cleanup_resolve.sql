-- "resolve": the post-comp cleanup's "mark resolved" -- an organizer looked
-- at a flagged activity and keeps its recorded times as they are, so the
-- cleanup stops flagging it. Logged like any other action (who/when), no
-- column of its own.
ALTER TABLE announcements DROP CONSTRAINT IF EXISTS announcements_action_check;
ALTER TABLE announcements ADD CONSTRAINT announcements_action_check
    CHECK (action IN ('advance', 'finish', 'revert', 'adjust', 'timer_start', 'timer_clear', 'timer_resume', 'resolve'));
