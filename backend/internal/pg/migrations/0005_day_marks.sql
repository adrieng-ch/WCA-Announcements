-- Per-room "end of day" / "start of day" markers. Like everything else here,
-- day marks are a per-ROOM concept: each stage declares its own day over and
-- reopened independently, same as its Advance/Finish/Revert pointer. This is
-- purely a log/report concern (an explicit boundary organizers can point to,
-- distinct from the day_number the report derives from scheduled dates) and
-- never gates or affects a room's own Advance/Finish/Revert.
CREATE TABLE IF NOT EXISTS day_marks (
    id          BIGSERIAL PRIMARY KEY,
    room_id     BIGINT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    action      TEXT NOT NULL CHECK (action IN ('day_end', 'day_start')),
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_day_marks_room ON day_marks (room_id, occurred_at);
