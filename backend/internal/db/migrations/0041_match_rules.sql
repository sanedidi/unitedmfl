-- Season 2 match rules: 20-minute halves, Secret cards at the 7th minute of each
-- half (the clock stops until the operator resumes it) and the red ball in the
-- last 3 minutes of each half (every goal then counts twice).
ALTER TABLE matches
    ADD COLUMN IF NOT EXISTS half_minutes      SMALLINT NOT NULL DEFAULT 20 CHECK (half_minutes BETWEEN 5 AND 60),
    ADD COLUMN IF NOT EXISTS card_minute       SMALLINT NOT NULL DEFAULT 7  CHECK (card_minute BETWEEN 0 AND 59),  -- 0: no Secret cards
    ADD COLUMN IF NOT EXISTS red_ball_minutes  SMALLINT NOT NULL DEFAULT 3  CHECK (red_ball_minutes BETWEEN 0 AND 30), -- 0: no red ball
    ADD COLUMN IF NOT EXISTS clock_paused      BOOLEAN  NOT NULL DEFAULT false, -- stopped inside a half (clock_offset_sec holds the time)
    ADD COLUMN IF NOT EXISTS sc_stage          TEXT     NOT NULL DEFAULT '' CHECK (sc_stage IN ('', 'pick', 'show')),
    ADD COLUMN IF NOT EXISTS sc_half           SMALLINT NOT NULL DEFAULT 0, -- the last half whose card break has started
    ADD COLUMN IF NOT EXISTS sc_show_at        TIMESTAMPTZ,                -- the board plays the card videos from here
    ADD COLUMN IF NOT EXISTS red_ball_ack_half SMALLINT NOT NULL DEFAULT 0; -- the operator confirmed the red ball is on the pitch

-- matches already played keep the old 45-minute halves and no new rules
UPDATE matches SET half_minutes = 45, card_minute = 0, red_ball_minutes = 0
WHERE status IN ('finished', 'cancelled');

-- a goal with the red ball on the pitch counts twice
ALTER TABLE match_events ADD COLUMN IF NOT EXISTS value SMALLINT NOT NULL DEFAULT 1 CHECK (value IN (1, 2));

CREATE TABLE IF NOT EXISTS match_cards (
    match_id   BIGINT   NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    half       SMALLINT NOT NULL CHECK (half IN (1, 2)),
    side       TEXT     NOT NULL CHECK (side IN ('home', 'away')),
    card       TEXT     NOT NULL CHECK (card IN ('plus', 'freeze', 'penalty', 'blank')),
    used       BOOLEAN  NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (match_id, half, side)
);
