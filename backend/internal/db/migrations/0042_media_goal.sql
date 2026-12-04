-- Season 2: a goal scored by a media person (players.is_media) counts twice,
-- three times in the red ball window. Penalties and own goals follow the
-- red ball rule only. Off for the matches already played.
ALTER TABLE matches ADD COLUMN IF NOT EXISTS media_goal_bonus BOOLEAN NOT NULL DEFAULT true;
UPDATE matches SET media_goal_bonus = false WHERE status IN ('finished', 'cancelled');

ALTER TABLE match_events DROP CONSTRAINT IF EXISTS match_events_value_check;
ALTER TABLE match_events ADD CONSTRAINT match_events_value_check CHECK (value BETWEEN 1 AND 3);
