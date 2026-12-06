-- POWER BALL: at the start of the window (17:00 of a 20-minute half) the clock
-- stops by itself until the operator says the ball is in play. red_pause_half
-- remembers the half it already happened in (1 or 2), like sc_half for the cards.
ALTER TABLE matches ADD COLUMN IF NOT EXISTS red_pause_half SMALLINT NOT NULL DEFAULT 0;
