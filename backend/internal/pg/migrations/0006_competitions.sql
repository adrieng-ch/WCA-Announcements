-- Multi-competition support: every table gains a competition scope instead
-- of the app assuming one globally-loaded competition. WCIF room/activity
-- ids are only unique WITHIN one competition's export, so every primary key
-- becomes (competition_id, id) and every lookup must be scoped by it.
--
-- `competitions` replaces the old generic `meta` key-value table (which only
-- ever held competition-scoped keys) with typed columns, and is the anchor
-- every other table's competition_id references.
CREATE TABLE IF NOT EXISTS competitions (
    id                  TEXT PRIMARY KEY,        -- WCA competition id, e.g. "SwissNationals2026"
    name                TEXT NOT NULL,
    timezone            TEXT NOT NULL,
    wcif_path           TEXT,
    schedule_errors     TEXT NOT NULL DEFAULT '[]',
    authorized_user_ids TEXT NOT NULL DEFAULT '[]',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Backfill from the old singleton meta row, if this DB predates multi-comp
-- support. Safe to re-run: ON CONFLICT DO NOTHING.
DO $$
DECLARE
    comp_id TEXT;
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'meta') THEN
        SELECT value INTO comp_id FROM meta WHERE key = 'competition_id';
        IF comp_id IS NOT NULL AND comp_id <> '' THEN
            INSERT INTO competitions (id, name, timezone, wcif_path, schedule_errors, authorized_user_ids)
            SELECT
                comp_id,
                comp_id,
                COALESCE((SELECT value FROM meta WHERE key = 'timezone'), 'UTC'),
                (SELECT value FROM meta WHERE key = 'wcif_path'),
                COALESCE((SELECT value FROM meta WHERE key = 'schedule_errors'), '[]'),
                COALESCE((SELECT value FROM meta WHERE key = 'authorized_user_ids'), '[]')
            ON CONFLICT (id) DO NOTHING;
        END IF;
    END IF;
END $$;

-- Add competition_id to every table (static ALTER TABLEs so sqlc's schema
-- parser -- which reads this whole migrations directory, see sqlc.yaml --
-- can see the new column; a dynamic EXECUTE loop is invisible to it), then
-- backfill each from the single pre-existing competition. A fresh DB has
-- none, so the backfill UPDATEs are no-ops. Safe to re-run: ADD COLUMN IF
-- NOT EXISTS, and the backfill only touches rows still missing it.
ALTER TABLE rooms             ADD COLUMN IF NOT EXISTS competition_id TEXT;
ALTER TABLE activities        ADD COLUMN IF NOT EXISTS competition_id TEXT;
ALTER TABLE sync_groups       ADD COLUMN IF NOT EXISTS competition_id TEXT;
ALTER TABLE sync_group_rooms  ADD COLUMN IF NOT EXISTS competition_id TEXT;
ALTER TABLE announcements     ADD COLUMN IF NOT EXISTS competition_id TEXT;
ALTER TABLE assignments       ADD COLUMN IF NOT EXISTS competition_id TEXT;
ALTER TABLE day_marks         ADD COLUMN IF NOT EXISTS competition_id TEXT;

UPDATE rooms             SET competition_id = (SELECT id FROM competitions ORDER BY created_at LIMIT 1) WHERE competition_id IS NULL;
UPDATE activities        SET competition_id = (SELECT id FROM competitions ORDER BY created_at LIMIT 1) WHERE competition_id IS NULL;
UPDATE sync_groups       SET competition_id = (SELECT id FROM competitions ORDER BY created_at LIMIT 1) WHERE competition_id IS NULL;
UPDATE sync_group_rooms  SET competition_id = (SELECT id FROM competitions ORDER BY created_at LIMIT 1) WHERE competition_id IS NULL;
UPDATE announcements     SET competition_id = (SELECT id FROM competitions ORDER BY created_at LIMIT 1) WHERE competition_id IS NULL;
UPDATE assignments       SET competition_id = (SELECT id FROM competitions ORDER BY created_at LIMIT 1) WHERE competition_id IS NULL;
UPDATE day_marks         SET competition_id = (SELECT id FROM competitions ORDER BY created_at LIMIT 1) WHERE competition_id IS NULL;

ALTER TABLE rooms            ALTER COLUMN competition_id SET NOT NULL;
ALTER TABLE activities       ALTER COLUMN competition_id SET NOT NULL;
ALTER TABLE sync_groups      ALTER COLUMN competition_id SET NOT NULL;
ALTER TABLE sync_group_rooms ALTER COLUMN competition_id SET NOT NULL;
ALTER TABLE announcements    ALTER COLUMN competition_id SET NOT NULL;
ALTER TABLE assignments      ALTER COLUMN competition_id SET NOT NULL;
ALTER TABLE day_marks        ALTER COLUMN competition_id SET NOT NULL;

-- Swap every single-column PK for the composite (competition_id, id) form,
-- and rebuild the FKs that point at them, ALL inside one guard keyed on
-- whether it already happened. This whole block is NOT naturally idempotent
-- (a composite PK, once added, can't be blindly dropped and re-added next
-- boot -- the very FKs this block just created would block the drop, same
-- error, just with the new constraint names) so it must run at most once.
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'rooms_competition_fk') THEN
        -- Drop every OLD foreign key that points at a table whose PK is about
        -- to change shape, before any PK is dropped -- a FK depends on a
        -- unique index existing on the columns it references.
        ALTER TABLE activities       DROP CONSTRAINT IF EXISTS activities_room_id_fkey;
        ALTER TABLE sync_group_rooms DROP CONSTRAINT IF EXISTS sync_group_rooms_sync_group_id_fkey;
        ALTER TABLE sync_group_rooms DROP CONSTRAINT IF EXISTS sync_group_rooms_room_id_fkey;
        ALTER TABLE day_marks        DROP CONSTRAINT IF EXISTS day_marks_room_id_fkey;

        ALTER TABLE rooms            DROP CONSTRAINT IF EXISTS rooms_pkey;
        ALTER TABLE activities       DROP CONSTRAINT IF EXISTS activities_pkey;
        ALTER TABLE sync_groups      DROP CONSTRAINT IF EXISTS sync_groups_pkey;
        ALTER TABLE sync_group_rooms DROP CONSTRAINT IF EXISTS sync_group_rooms_pkey;
        ALTER TABLE assignments      DROP CONSTRAINT IF EXISTS assignments_pkey;

        ALTER TABLE rooms            ADD PRIMARY KEY (competition_id, id);
        ALTER TABLE activities       ADD PRIMARY KEY (competition_id, id);
        ALTER TABLE sync_groups      ADD PRIMARY KEY (competition_id, id);
        ALTER TABLE sync_group_rooms ADD PRIMARY KEY (competition_id, sync_group_id, room_id);
        ALTER TABLE assignments      ADD PRIMARY KEY (competition_id, activity_id, person_name, role);

        ALTER TABLE rooms ADD CONSTRAINT rooms_competition_fk FOREIGN KEY (competition_id) REFERENCES competitions(id) ON DELETE CASCADE;
        ALTER TABLE activities ADD CONSTRAINT activities_room_fk FOREIGN KEY (competition_id, room_id) REFERENCES rooms(competition_id, id) ON DELETE CASCADE;
        ALTER TABLE sync_groups ADD CONSTRAINT sync_groups_competition_fk FOREIGN KEY (competition_id) REFERENCES competitions(id) ON DELETE CASCADE;
        ALTER TABLE sync_group_rooms ADD CONSTRAINT sync_group_rooms_group_fk FOREIGN KEY (competition_id, sync_group_id) REFERENCES sync_groups(competition_id, id) ON DELETE CASCADE;
        ALTER TABLE sync_group_rooms ADD CONSTRAINT sync_group_rooms_room_fk FOREIGN KEY (competition_id, room_id) REFERENCES rooms(competition_id, id) ON DELETE CASCADE;
        ALTER TABLE announcements ADD CONSTRAINT announcements_competition_fk FOREIGN KEY (competition_id) REFERENCES competitions(id) ON DELETE CASCADE;
        ALTER TABLE assignments ADD CONSTRAINT assignments_competition_fk FOREIGN KEY (competition_id) REFERENCES competitions(id) ON DELETE CASCADE;
        ALTER TABLE day_marks ADD CONSTRAINT day_marks_room_fk FOREIGN KEY (competition_id, room_id) REFERENCES rooms(competition_id, id) ON DELETE CASCADE;
    END IF;
END $$;

DROP TABLE IF EXISTS meta;

CREATE INDEX IF NOT EXISTS idx_activities_competition    ON activities (competition_id);
CREATE INDEX IF NOT EXISTS idx_sync_groups_competition    ON sync_groups (competition_id, round_code);
CREATE INDEX IF NOT EXISTS idx_announcements_competition  ON announcements (competition_id, room_id, occurred_at);
CREATE INDEX IF NOT EXISTS idx_assignments_competition    ON assignments (competition_id, activity_id);
CREATE INDEX IF NOT EXISTS idx_day_marks_competition      ON day_marks (competition_id, room_id, occurred_at);
