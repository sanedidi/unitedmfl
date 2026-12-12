-- The starting score may also be negative (e.g. a team is fined -1 and the
-- match starts «-1:0»): allow -9…9 instead of 0…9.
ALTER TABLE matches DROP CONSTRAINT IF EXISTS matches_home_start_goals_check;
ALTER TABLE matches DROP CONSTRAINT IF EXISTS matches_away_start_goals_check;
ALTER TABLE matches ADD CONSTRAINT matches_home_start_goals_check CHECK (home_start_goals BETWEEN -9 AND 9);
ALTER TABLE matches ADD CONSTRAINT matches_away_start_goals_check CHECK (away_start_goals BETWEEN -9 AND 9);
