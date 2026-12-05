-- Season 2: Bullitality before the 1st half — one kick each; if only one team
-- scores, the match starts 1:0 for it, otherwise 0:0. Kept like the media
-- penalty: the same kicks table, a series column tells them apart.
ALTER TABLE matches
    ADD COLUMN IF NOT EXISTS bp_stage   TEXT NOT NULL DEFAULT '' CHECK (bp_stage IN ('', 'on', 'done')),
    ADD COLUMN IF NOT EXISTS bp_winner  TEXT NOT NULL DEFAULT '' CHECK (bp_winner IN ('', 'home', 'away', 'draw')),
    ADD COLUMN IF NOT EXISTS bp_done_at TIMESTAMPTZ;

ALTER TABLE media_penalties
    ADD COLUMN IF NOT EXISTS series TEXT NOT NULL DEFAULT 'media' CHECK (series IN ('media', 'bullet'));
