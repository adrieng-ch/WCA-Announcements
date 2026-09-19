-- sqlc source. The checked-in internal/pg/db/*.go is hand-maintained to match
-- `sqlc generate` output (pgx/v5). Regenerate with `sqlc generate` from api/.

-- name: Reset :exec
TRUNCATE rooms, activities, sync_groups, sync_group_rooms, announcements, meta, assignments, day_marks RESTART IDENTITY CASCADE;

-- name: InsertRoom :exec
INSERT INTO rooms (id, name, color) VALUES ($1, $2, $3);

-- name: InsertActivity :exec
INSERT INTO activities
(id, room_id, activity_code, name, is_round, round_code, group_number, round_name, scheduled_start, scheduled_end)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10);

-- name: InsertSyncGroup :exec
INSERT INTO sync_groups (id, round_code, scheduled_start) VALUES ($1, $2, $3);

-- name: InsertSyncGroupRoom :exec
INSERT INTO sync_group_rooms (sync_group_id, room_id) VALUES ($1, $2);

-- name: SetMeta :exec
INSERT INTO meta (key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = excluded.value;

-- name: ListMeta :many
SELECT key, value FROM meta;

-- name: ListRooms :many
SELECT id, name, color, current_activity_id FROM rooms ORDER BY id;

-- name: GetRoom :one
SELECT id, name, color, current_activity_id FROM rooms WHERE id = $1;

-- name: GetActivity :one
SELECT * FROM activities WHERE id = $1;

-- name: CurrentActivity :one
SELECT * FROM activities WHERE room_id = $1 AND status = 'current' LIMIT 1;

-- Only real rounds (is_round) occupy the pointer: "other-*" logistics blocks
-- (lunch, checkin, ...) are schedule/display metadata only, never something
-- to Advance/Finish through. See NextOtherActivity for the display-only side.
-- name: NextPending :one
SELECT * FROM activities WHERE room_id = $1 AND status = 'pending' AND is_round ORDER BY scheduled_start LIMIT 1;

-- name: NextUp :many
SELECT * FROM activities WHERE room_id = $1 AND status = 'pending' AND is_round ORDER BY scheduled_start LIMIT $2;

-- name: LatestDone :one
SELECT * FROM activities WHERE room_id = $1 AND status = 'done' ORDER BY scheduled_start DESC LIMIT 1;

-- name: Counts :one
SELECT
  count(*) FILTER (WHERE status = 'done' AND in_schedule AND is_round)    AS done,
  count(*) FILTER (WHERE status = 'pending' AND in_schedule AND is_round) AS pending
FROM activities WHERE room_id = $1;

-- name: NextOtherActivity :one
-- The next non-round logistics block (lunch, checkin, ...) at or after
-- `after` -- display-only, see the comment above NextPending.
SELECT * FROM activities
WHERE room_id = $1 AND NOT is_round AND in_schedule AND scheduled_start >= $2
ORDER BY scheduled_start LIMIT 1;

-- name: OverlappingOtherActivities :many
-- Non-round logistics blocks running in PARALLEL with [$2, $3) -- a
-- different event's prep alongside the current round, not a "next" gap.
SELECT * FROM activities
WHERE room_id = $1 AND NOT is_round AND in_schedule
  AND scheduled_start < $3 AND scheduled_end > $2
ORDER BY scheduled_start;

-- name: GroupActivityIDs :many
SELECT id FROM activities
WHERE room_id = $1 AND round_code = $2 AND group_number IS NOT NULL
ORDER BY scheduled_start, group_number;

-- name: SyncGroupID :one
SELECT sg.id FROM sync_groups sg
JOIN sync_group_rooms sgr ON sgr.sync_group_id = sg.id
WHERE sg.round_code = $1 AND sgr.room_id = $2 LIMIT 1;

-- name: OtherRoomsInSyncGroup :many
SELECT r.id, r.name, r.color, r.current_activity_id FROM sync_group_rooms sgr
JOIN rooms r ON r.id = sgr.room_id
WHERE sgr.sync_group_id = $1 AND sgr.room_id != $2 ORDER BY r.name;

-- name: LastAnnouncement :one
SELECT action, activity_id FROM announcements
WHERE room_id = $1 ORDER BY occurred_at DESC, id DESC LIMIT 1;

-- name: AllActivities :many
SELECT sqlc.embed(activities), r.name AS room_name
FROM activities JOIN rooms r ON r.id = activities.room_id
ORDER BY r.name, activities.scheduled_start, activities.activity_code;

-- name: OperatorLog :many
SELECT r.name AS room, a.activity_code, a.name, an.action, an.occurred_at
FROM announcements an
JOIN activities a ON a.id = an.activity_id
JOIN rooms r ON r.id = an.room_id
ORDER BY an.occurred_at, an.id;

-- name: SetRoomPointer :exec
UPDATE rooms SET current_activity_id = $2 WHERE id = $1;

-- name: MarkDone :exec
UPDATE activities SET status = 'done', actual_end = $2 WHERE id = $1;

-- name: MarkCurrent :exec
UPDATE activities SET status = 'current', actual_start = $2 WHERE id = $1;

-- name: RestoreCurrent :exec
UPDATE activities SET status = 'current', actual_end = NULL WHERE id = $1;

-- name: MarkPending :exec
UPDATE activities SET status = 'pending', actual_start = NULL, actual_end = NULL WHERE id = $1;

-- name: AddAnnouncement :exec
INSERT INTO announcements (room_id, activity_id, action, occurred_at) VALUES ($1, $2, $3, $4);

-- name: SetActualTimes :exec
UPDATE activities SET actual_start = $2, actual_end = $3 WHERE id = $1;

-- name: SetTimerStart :exec
UPDATE activities SET timer_started_at = $2 WHERE id = $1;

-- ---- reconcile (mid-competition schedule edits) ----

-- name: UpdateActivitySchedule :exec
UPDATE activities SET
  room_id = $2, activity_code = $3, name = $4, is_round = $5,
  round_code = $6, group_number = $7, round_name = $8,
  scheduled_start = $9, scheduled_end = $10, in_schedule = true
WHERE id = $1;

-- name: SetInSchedule :exec
UPDATE activities SET in_schedule = $2 WHERE id = $1;

-- name: DeleteActivity :exec
DELETE FROM activities WHERE id = $1;

-- name: ClearSyncGroups :exec
DELETE FROM sync_group_rooms;

-- name: ClearSyncGroupsHead :exec
DELETE FROM sync_groups;

-- name: RederiveRoomPointers :exec
UPDATE rooms r SET current_activity_id =
  (SELECT a.id FROM activities a WHERE a.room_id = r.id AND a.status = 'current' LIMIT 1);

-- ---- assignments (competitor / scrambler / runner per activity) ----

-- name: InsertAssignment :exec
INSERT INTO assignments (activity_id, person_name, role, station) VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING;

-- name: ClearAssignments :exec
DELETE FROM assignments;

-- name: AssignmentsForActivity :many
SELECT person_name, role, station FROM assignments
WHERE activity_id = $1
ORDER BY role, station NULLS LAST, person_name;

-- ---- day marks (per-room "end of day" / "start of day") ----

-- name: AddDayMark :exec
INSERT INTO day_marks (room_id, action, occurred_at) VALUES ($1, $2, $3);

-- name: DayMarksForRoom :many
SELECT id, room_id, action, occurred_at FROM day_marks WHERE room_id = $1 ORDER BY occurred_at, id;

-- name: AllDayMarks :many
SELECT id, room_id, action, occurred_at FROM day_marks ORDER BY occurred_at, id;

-- name: SetDayMarkTime :exec
UPDATE day_marks SET occurred_at = $2 WHERE id = $1;
