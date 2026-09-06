-- WCA round-announcement system schema (Postgres).
--
-- IDs are the WCIF ids directly: they are unique per schedule and stable, so
-- there is no surrogate/natural split. A competition swap TRUNCATEs every
-- table and reloads -- the schema itself is never dropped.

CREATE TABLE IF NOT EXISTS rooms (
    id                  BIGINT PRIMARY KEY,          -- WCIF room id
    name                TEXT   NOT NULL,
    color               TEXT,
    -- Denormalised pointer to whatever this room is showing right now.
    -- NULL before the first advance and after finish(). Each room's pointer
    -- moves independently; there is no cross-room gate.
    current_activity_id BIGINT
);

-- Live state lives here, per room. Group support: when a round has
-- childActivities the GROUP rows land here (activity_code "333-r1-g2",
-- group_number 2), not the round row. round_code ("333-r1") is shared by
-- every group of a round and is what all clustering keys on. For a
-- round-granularity schedule group_number is NULL and round_code is the
-- event+round part of activity_code.
CREATE TABLE IF NOT EXISTS activities (
    id              BIGINT PRIMARY KEY,              -- WCIF activity id
    room_id         BIGINT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    activity_code   TEXT   NOT NULL,
    name            TEXT   NOT NULL,
    is_round        BOOLEAN NOT NULL,                -- round OR a group in one
    round_code      TEXT,                            -- NULL for logistics
    group_number    INTEGER,                         -- NULL => this row IS the round
    round_name      TEXT,                            -- round's name even on a group row
    scheduled_start TIMESTAMPTZ NOT NULL,
    scheduled_end   TIMESTAMPTZ NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'current', 'done')),
    actual_start    TIMESTAMPTZ,
    actual_end      TIMESTAMPTZ
);

-- Label-only clustering. One row per (round_code, scheduled start); keyed on
-- round_code so two stages running different GROUPS of the same round at the
-- same start are still one cluster. sibling_status() is the only runtime
-- reader; nothing here blocks an advance.
CREATE TABLE IF NOT EXISTS sync_groups (
    id              BIGINT PRIMARY KEY,
    round_code      TEXT NOT NULL,
    scheduled_start TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_group_rooms (
    sync_group_id BIGINT NOT NULL REFERENCES sync_groups(id) ON DELETE CASCADE,
    room_id       BIGINT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    PRIMARY KEY (sync_group_id, room_id)
);

-- Append-only operator action log. Source for the end-of-competition
-- planned-vs-actual export.
CREATE TABLE IF NOT EXISTS announcements (
    id          BIGSERIAL PRIMARY KEY,
    room_id     BIGINT NOT NULL,
    activity_id BIGINT NOT NULL,
    action      TEXT NOT NULL CHECK (action IN ('advance', 'finish', 'revert')),
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Competition-wide facts: competition_id, timezone (IANA), wcif_path (the
-- cached WCIF this was seeded from), schedule_errors (JSON pre-comp gate).
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_activities_room_start   ON activities (room_id, scheduled_start);
CREATE INDEX IF NOT EXISTS idx_activities_room_status  ON activities (room_id, status);
CREATE INDEX IF NOT EXISTS idx_activities_room_round   ON activities (room_id, round_code);
CREATE INDEX IF NOT EXISTS idx_sync_groups_round       ON sync_groups (round_code);
CREATE INDEX IF NOT EXISTS idx_announcements_room      ON announcements (room_id, occurred_at);
