-- Season 2: the media penalty series at half time. Each team takes 3 kicks;
-- the team that scores more gets one goal on the main score (a draw: nobody).
-- The series stops as soon as the result is decided.
ALTER TABLE matches
    ADD COLUMN IF NOT EXISTS mp_stage   TEXT NOT NULL DEFAULT '' CHECK (mp_stage IN ('', 'on', 'done')),
    ADD COLUMN IF NOT EXISTS mp_winner  TEXT NOT NULL DEFAULT '' CHECK (mp_winner IN ('', 'home', 'away', 'draw')),
    ADD COLUMN IF NOT EXISTS mp_done_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS media_penalties (
    id         BIGSERIAL PRIMARY KEY,
    match_id   BIGINT      NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    side       TEXT        NOT NULL CHECK (side IN ('home', 'away')),
    scored     BOOLEAN     NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS media_penalties_match ON media_penalties (match_id, id);
