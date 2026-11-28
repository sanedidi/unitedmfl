-- Strict kit mode: the kit becomes one approved master picture («etalon») and
-- the AI paints only each person's head onto it, so the kit and its sponsor
-- logos are never redrawn per player.
ALTER TABLE teams
    ADD COLUMN IF NOT EXISTS kit_upright_url      TEXT  NOT NULL DEFAULT '', -- the kit photo turned upright by the passport step
    ADD COLUMN IF NOT EXISTS kit_passport         JSONB,                     -- what is printed on the kit, element by element
    ADD COLUMN IF NOT EXISTS kit_passport_status  TEXT  NOT NULL DEFAULT ''
        CHECK (kit_passport_status IN ('', 'running', 'ready', 'error')),
    ADD COLUMN IF NOT EXISTS kit_passport_error   TEXT  NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS kit_etalon_url       TEXT  NOT NULL DEFAULT '', -- the master (PNG) shown to the admin and sent to the model
    ADD COLUMN IF NOT EXISTS kit_etalon_alpha_url TEXT  NOT NULL DEFAULT '', -- where a head may replace master pixels (PNG)
    ADD COLUMN IF NOT EXISTS kit_etalon_zone      JSONB,                     -- the square around the head that the model paints
    ADD COLUMN IF NOT EXISTS kit_etalon_status    TEXT  NOT NULL DEFAULT ''
        CHECK (kit_etalon_status IN ('', 'running', 'draft', 'approved', 'error')),
    ADD COLUMN IF NOT EXISTS kit_etalon_error     TEXT  NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS kit_etalon_meta      JSONB,                     -- model, quality, cut-out kind, who approved and when
    ADD COLUMN IF NOT EXISTS kit_usage            JSONB;                     -- tokens spent on the passport and the master

-- kit_usage: tokens of the person's last generation; kit_src: master + photo it was made from
ALTER TABLE players
    ADD COLUMN IF NOT EXISTS kit_usage JSONB,
    ADD COLUMN IF NOT EXISTS kit_src   TEXT NOT NULL DEFAULT '';
ALTER TABLE team_staff
    ADD COLUMN IF NOT EXISTS kit_usage JSONB,
    ADD COLUMN IF NOT EXISTS kit_src   TEXT NOT NULL DEFAULT '';
