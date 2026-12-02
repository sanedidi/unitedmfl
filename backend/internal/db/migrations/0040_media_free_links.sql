-- Media reja: Instagram links a team manager sent while the team had no open
-- task. They are accepted as they are and shown to moderators.
CREATE TABLE IF NOT EXISTS media_free_links (
    id           BIGSERIAL   PRIMARY KEY,
    team_id      BIGINT      NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    link         TEXT        NOT NULL,
    checks       JSONB       NOT NULL DEFAULT '{}',
    submitted_by TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (team_id, link)
);
CREATE INDEX IF NOT EXISTS media_free_links_created_idx ON media_free_links (created_at DESC);
