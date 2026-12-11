-- Goals a team gets before kick-off (e.g. the other team is fined): the match
-- starts from them, «1:0» for the team that was not fined. Added to the score
-- like the Bullitality point.
ALTER TABLE matches
    ADD COLUMN IF NOT EXISTS home_start_goals SMALLINT NOT NULL DEFAULT 0 CHECK (home_start_goals BETWEEN 0 AND 9),
    ADD COLUMN IF NOT EXISTS away_start_goals SMALLINT NOT NULL DEFAULT 0 CHECK (away_start_goals BETWEEN 0 AND 9),
    ADD COLUMN IF NOT EXISTS start_goals_note TEXT NOT NULL DEFAULT '';
