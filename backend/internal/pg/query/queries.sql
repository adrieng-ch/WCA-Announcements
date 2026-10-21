-- sqlc source. The checked-in internal/pg/db/*.go is hand-maintained to match
-- `sqlc generate` output (pgx/v5). Regenerate with `sqlc generate` from api/.

-- ---- competitions ----

-- name: UpsertCompetition :exec
INSERT INTO competitions (id, name, timezone, wcif_path, schedule_errors, authorized_user_ids, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, now())
ON CONFLICT (id) DO UPDATE SET
  name = excluded.name, timezone = excluded.timezone, wcif_path = excluded.wcif_path,
  schedule_errors = excluded.schedule_errors, authorized_user_ids = excluded.authorized_user_ids,
  updated_at = now();

-- name: GetCompetition :one
SELECT * FROM competitions WHERE id = $1;

-- name: ListCompetitions :many
SELECT
  c.id, c.name, c.timezone, c.created_at, c.updated_at,
  -- DISTINCT: rooms x activities are joined, so each would count once per
  -- row of the other (a 4-room comp read as 732 rooms)
  count(DISTINCT r.id) AS room_count,
  count(DISTINCT a.id) FILTER (WHERE a.status IN ('pending','current') AND a.in_schedule AND a.is_round) AS open_count
FROM competitions c
LEFT JOIN rooms r ON r.competition_id = c.id
LEFT JOIN activities a ON a.competition_id = c.id
GROUP BY c.id
ORDER BY c.created_at DESC;

-- name: ResetCompetition :exec
DELETE FROM competitions WHERE id = $1; -- cascades to every scoped table

-- name: InsertRoom :exec
INSERT INTO rooms (competition_id, id, name, color) VALUES ($1, $2, $3, $4);

-- name: InsertActivity :exec
INSERT INTO activities
(competition_id, id, room_id, activity_code, name, is_round, round_code, group_number, round_name, scheduled_start, scheduled_end)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11);

-- name: InsertSyncGroup :exec
INSERT INTO sync_groups (competition_id, id, round_code, scheduled_start) VALUES ($1, $2, $3, $4);

-- name: InsertSyncGroupRoom :exec
INSERT INTO sync_group_rooms (competition_id, sync_group_id, room_id) VALUES ($1, $2, $3);

-- name: ListRooms :many
SELECT id, name, color, current_activity_id FROM rooms WHERE competition_id = $1 ORDER BY id;

-- name: GetRoom :one
SELECT id, name, color, current_activity_id FROM rooms WHERE competition_id = $1 AND id = $2;

-- name: GetActivity :one
SELECT * FROM activities WHERE competition_id = $1 AND id = $2;

-- name: CurrentActivity :one
SELECT * FROM activities WHERE competition_id = $1 AND room_id = $2 AND status = 'current' LIMIT 1;

-- Only real rounds (is_round) occupy the pointer: "other-*" logistics blocks
-- (lunch, checkin, ...) are schedule/display metadata only, never something
-- to Advance/Finish through. See NextOtherActivity for the display-only side.
-- name: NextPending :one
SELECT * FROM activities WHERE competition_id = $1 AND room_id = $2 AND status = 'pending' AND is_round ORDER BY scheduled_start LIMIT 1;

-- name: NextUp :many
SELECT * FROM activities WHERE competition_id = $1 AND room_id = $2 AND status = 'pending' AND is_round ORDER BY scheduled_start LIMIT $3;

-- name: LatestDone :one
-- Rounds only: a logistics block (lunch) can be marked done by a post-comp
-- time correction, and must never become Revert's "previous" activity.
SELECT * FROM activities WHERE competition_id = $1 AND room_id = $2 AND status = 'done' AND is_round ORDER BY scheduled_start DESC LIMIT 1;

-- name: Counts :one
SELECT
  -- done includes rounds that ran here and later left the schedule: the
  -- stage still ran them, and a running one counts as current meanwhile
  count(*) FILTER (WHERE status = 'done' AND is_round)                    AS done,
  count(*) FILTER (WHERE status = 'pending' AND in_schedule AND is_round) AS pending
FROM activities WHERE competition_id = $1 AND room_id = $2;

-- name: NextOtherActivity :one
-- The next non-round logistics block (lunch, checkin, ...) at or after
-- `after` -- display-only, see the comment above NextPending.
SELECT * FROM activities
WHERE competition_id = $1 AND room_id = $2 AND NOT is_round AND in_schedule AND scheduled_start >= $3
ORDER BY scheduled_start LIMIT 1;

-- name: NextBreak :one
-- The next venue-wide break (lunch/dinner) in ANY room at or after `after`:
-- the WCIF schedules it in one room, but every stage stops for it. Codes
-- must match engine.breakCodes.
SELECT * FROM activities
WHERE competition_id = $1 AND NOT is_round AND in_schedule
  AND activity_code IN ('other-lunch', 'other-dinner') AND scheduled_start >= $2
ORDER BY scheduled_start LIMIT 1;

-- name: OverlappingOtherActivities :many
-- Non-round logistics blocks running in PARALLEL with [$3, $4) -- a
-- different event's prep alongside the current round, not a "next" gap.
SELECT * FROM activities
WHERE competition_id = $1 AND room_id = $2 AND NOT is_round AND in_schedule
  AND scheduled_start < $4 AND scheduled_end > $3
ORDER BY scheduled_start;

-- name: GroupActivityIDs :many
SELECT id FROM activities
WHERE competition_id = $1 AND room_id = $2 AND round_code = $3 AND group_number IS NOT NULL
ORDER BY scheduled_start, group_number;

-- name: SyncGroupID :one
SELECT sg.id FROM sync_groups sg
JOIN sync_group_rooms sgr ON sgr.competition_id = sg.competition_id AND sgr.sync_group_id = sg.id
WHERE sg.competition_id = $1 AND sg.round_code = $2 AND sgr.room_id = $3 LIMIT 1;

-- name: OtherRoomsInSyncGroup :many
SELECT r.id, r.name, r.color, r.current_activity_id FROM sync_group_rooms sgr
JOIN rooms r ON r.competition_id = sgr.competition_id AND r.id = sgr.room_id
WHERE sgr.competition_id = $1 AND sgr.sync_group_id = $2 AND sgr.room_id != $3 ORDER BY r.name;

-- name: LastAnnouncement :one
-- Only stage moves: an adjust/timer entry logged after a Finish must not hide
-- that Finish from Revert.
SELECT action, activity_id FROM announcements
WHERE competition_id = $1 AND room_id = $2 AND action IN ('advance', 'finish', 'revert')
ORDER BY occurred_at DESC, id DESC LIMIT 1;

-- name: AllActivities :many
SELECT sqlc.embed(activities), r.name AS room_name
FROM activities JOIN rooms r ON r.competition_id = activities.competition_id AND r.id = activities.room_id
WHERE activities.competition_id = $1
ORDER BY r.name, activities.scheduled_start, activities.activity_code;

-- name: OperatorLog :many
-- The activity's current code/name, or the one logged with the action if
-- Reconcile has since deleted it.
SELECT r.name AS room, an.activity_id,
  COALESCE(a.activity_code, an.activity_code, '')::text AS activity_code,
  COALESCE(a.name, an.activity_name, '')::text AS name,
  an.action, an.occurred_at
FROM announcements an
LEFT JOIN activities a ON a.competition_id = an.competition_id AND a.id = an.activity_id
JOIN rooms r ON r.competition_id = an.competition_id AND r.id = an.room_id
WHERE an.competition_id = $1
ORDER BY an.occurred_at, an.id;

-- name: SetRoomPointer :exec
UPDATE rooms SET current_activity_id = $3 WHERE competition_id = $1 AND id = $2;

-- name: MarkDone :exec
UPDATE activities SET status = 'done', actual_end = $3 WHERE competition_id = $1 AND id = $2;

-- name: MarkCurrent :exec
UPDATE activities SET status = 'current', actual_start = $3 WHERE competition_id = $1 AND id = $2;

-- name: RestoreCurrent :exec
UPDATE activities SET status = 'current', actual_end = NULL WHERE competition_id = $1 AND id = $2;

-- name: MarkPending :exec
UPDATE activities SET status = 'pending', actual_start = NULL, actual_end = NULL, timer_started_at = NULL, timer_hidden = false WHERE competition_id = $1 AND id = $2;

-- name: AddAnnouncement :exec
INSERT INTO announcements (competition_id, room_id, activity_id, action, occurred_at, activity_code, activity_name)
SELECT $1, $2, $3, $4, $5, a.activity_code, a.name
FROM activities a WHERE a.competition_id = $1 AND a.id = $3;

-- name: SetActualTimes :exec
UPDATE activities SET actual_start = $3, actual_end = $4 WHERE competition_id = $1 AND id = $2;

-- name: SetTimerStart :exec
UPDATE activities SET timer_started_at = $3, timer_hidden = false WHERE competition_id = $1 AND id = $2;

-- name: SetTimerHidden :exec
UPDATE activities SET timer_hidden = $3 WHERE competition_id = $1 AND id = $2;

-- ---- reconcile (mid-competition schedule edits) ----

-- name: UpdateActivitySchedule :exec
UPDATE activities SET
  room_id = $3, activity_code = $4, name = $5, is_round = $6,
  round_code = $7, group_number = $8, round_name = $9,
  scheduled_start = $10, scheduled_end = $11, in_schedule = true
WHERE competition_id = $1 AND id = $2;

-- name: SetInSchedule :exec
UPDATE activities SET in_schedule = $3 WHERE competition_id = $1 AND id = $2;

-- name: DeleteActivity :exec
DELETE FROM activities WHERE competition_id = $1 AND id = $2;

-- name: ClearSyncGroups :exec
DELETE FROM sync_group_rooms WHERE competition_id = $1;

-- name: ClearSyncGroupsHead :exec
DELETE FROM sync_groups WHERE competition_id = $1;

-- name: RederiveRoomPointers :exec
UPDATE rooms r SET current_activity_id =
  (SELECT a.id FROM activities a WHERE a.competition_id = r.competition_id AND a.room_id = r.id AND a.status = 'current' LIMIT 1)
WHERE r.competition_id = $1;

-- ---- assignments (competitor / scrambler / runner per activity) ----

-- name: InsertAssignment :exec
INSERT INTO assignments (competition_id, activity_id, person_name, role, station) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT DO NOTHING;

-- name: ClearAssignments :exec
DELETE FROM assignments WHERE competition_id = $1;

-- name: AssignmentsForActivity :many
SELECT person_name, role, station FROM assignments
WHERE competition_id = $1 AND activity_id = $2
ORDER BY role, station NULLS LAST, person_name;

-- ---- day marks (per-room "end of day" / "start of day") ----

-- name: AddDayMark :exec
INSERT INTO day_marks (competition_id, room_id, action, occurred_at) VALUES ($1, $2, $3, $4);

-- name: DayMarksForRoom :many
SELECT id, room_id, action, occurred_at FROM day_marks WHERE competition_id = $1 AND room_id = $2 ORDER BY occurred_at, id;

-- name: AllDayMarks :many
SELECT id, room_id, action, occurred_at FROM day_marks WHERE competition_id = $1 ORDER BY occurred_at, id;

-- name: SetDayMarkTime :exec
UPDATE day_marks SET occurred_at = $2 WHERE id = $1;

-- name: DeleteDayMark :exec
DELETE FROM day_marks WHERE id = $1;

-- ---- activity notes (why a line ran late, ...) ----

-- name: UpsertActivityNote :exec
INSERT INTO activity_notes (competition_id, activity_id, note, updated_at, updated_by)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (competition_id, activity_id)
DO UPDATE SET note = EXCLUDED.note, updated_at = EXCLUDED.updated_at, updated_by = EXCLUDED.updated_by;

-- name: DeleteActivityNote :exec
DELETE FROM activity_notes WHERE competition_id = $1 AND activity_id = $2;

-- name: ActivityNotes :many
SELECT activity_id, note, updated_at, updated_by FROM activity_notes WHERE competition_id = $1;
