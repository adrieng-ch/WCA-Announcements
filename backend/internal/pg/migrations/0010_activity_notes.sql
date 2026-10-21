-- A free-text note on a schedule line, e.g. why a round ran late ("scrambler
-- shortage", "projector died"). Its own table rather than an activities
-- column: activities are SELECT * everywhere and rebuilt by Seed, a note is
-- an organizer's annotation that only needs to live as long as the row it
-- explains (cascades with it, so a pending activity Reconcile drops takes
-- its note along). Plain top-level DDL so sqlc sees it.
CREATE TABLE IF NOT EXISTS activity_notes (
    competition_id TEXT        NOT NULL,
    activity_id    BIGINT      NOT NULL,
    note           TEXT        NOT NULL,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by     TEXT        NOT NULL DEFAULT '',
    PRIMARY KEY (competition_id, activity_id),
    FOREIGN KEY (competition_id, activity_id) REFERENCES activities (competition_id, id) ON DELETE CASCADE
);
