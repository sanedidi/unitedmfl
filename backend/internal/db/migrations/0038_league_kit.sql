-- League kit (Liga formasi): one master picture for every team without a kit
-- of its own. The sample is an approved master of one team; its crest is
-- removed once by the AI (the draft), the admin approves it, and from then on
-- each team's master = that picture + the team's emblem, put on by code.
CREATE TABLE IF NOT EXISTS league_kit (
    id                  INT         PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled             BOOLEAN     NOT NULL DEFAULT false,
    -- the sample: copied from the source team's approved master
    source_team_id      BIGINT      REFERENCES teams(id) ON DELETE SET NULL,
    source_url          TEXT        NOT NULL DEFAULT '', -- master with the source crest (PNG)
    source_alpha_url    TEXT        NOT NULL DEFAULT '',
    source_zone         JSONB,
    source_passport     JSONB,
    source_has_number   BOOLEAN     NOT NULL DEFAULT false,
    source_number_style TEXT        NOT NULL DEFAULT '',
    -- the crest removed by the AI, waiting for the admin
    draft_url           TEXT        NOT NULL DEFAULT '',
    draft_status        TEXT        NOT NULL DEFAULT '' CHECK (draft_status IN ('', 'running', 'draft', 'error')),
    draft_error         TEXT        NOT NULL DEFAULT '',
    -- the approved template the teams are built from
    active_url          TEXT        NOT NULL DEFAULT '',
    active_alpha_url    TEXT        NOT NULL DEFAULT '',
    active_zone         JSONB,
    active_passport     JSONB,
    active_has_number   BOOLEAN     NOT NULL DEFAULT false,
    active_number_style TEXT        NOT NULL DEFAULT '',
    approved_at         TIMESTAMPTZ,
    approved_by         TEXT        NOT NULL DEFAULT '',
    -- where the emblem goes, in the master's pixels; mode: cut (plain background removed) | asis
    crest               JSONB       NOT NULL DEFAULT '{"x":330,"y":700,"size":140,"mode":"cut"}',
    usage               JSONB,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO league_kit (id) VALUES (1) ON CONFLICT DO NOTHING;

-- the team's master comes from the league kit (the team has no kit of its own)
ALTER TABLE teams ADD COLUMN IF NOT EXISTS kit_league BOOLEAN NOT NULL DEFAULT false;
