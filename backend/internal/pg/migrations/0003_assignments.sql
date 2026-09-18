-- Per-activity staff/competitor assignments from persons[].assignments in the
-- WCIF. Only the roles the displays show are stored: competitor, scrambler,
-- runner (judges and other staff are dropped at ingest). Derived data --
-- wiped and rebuilt on every seed/reconcile.
CREATE TABLE IF NOT EXISTS assignments (
    activity_id BIGINT  NOT NULL,
    person_name TEXT    NOT NULL,
    role        TEXT    NOT NULL CHECK (role IN ('competitor', 'scrambler', 'runner')),
    station     INTEGER,
    PRIMARY KEY (activity_id, person_name, role)
);

CREATE INDEX IF NOT EXISTS idx_assignments_activity ON assignments (activity_id);
