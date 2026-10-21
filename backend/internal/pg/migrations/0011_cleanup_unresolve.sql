-- "unresolve": reopen a cleanup item marked resolved by mistake. The latest
-- of resolve/unresolve for an activity wins (engine.CleanupSuggestions).
ALTER TABLE announcements DROP CONSTRAINT IF EXISTS announcements_action_check;
ALTER TABLE announcements ADD CONSTRAINT announcements_action_check
    CHECK (action IN ('advance', 'finish', 'revert', 'adjust', 'timer_start', 'timer_clear', 'timer_resume', 'resolve', 'unresolve'));
