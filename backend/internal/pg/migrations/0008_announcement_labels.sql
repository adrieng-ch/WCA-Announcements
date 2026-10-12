-- The operator log keeps the activity's code/name as they were when the
-- action was logged: Reconcile deletes a pending activity that left the
-- schedule, and one that was advanced then reverted already has log rows
-- that must not vanish from log.csv with it. Plain top-level DDL so sqlc
-- sees the columns.
ALTER TABLE announcements ADD COLUMN IF NOT EXISTS activity_code TEXT;
ALTER TABLE announcements ADD COLUMN IF NOT EXISTS activity_name TEXT;

UPDATE announcements an SET activity_code = a.activity_code, activity_name = a.name
FROM activities a
WHERE a.competition_id = an.competition_id AND a.id = an.activity_id AND an.activity_code IS NULL;
