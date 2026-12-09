-- Ijtimoiy tarmoqlar: one post published to Instagram, YouTube and TikTok at
-- once, with a format per platform (Reels / Post / Stories / Karusel,
-- Shorts / Video, Video / Foto).

-- The league's accounts, one row per platform. Tokens are AES-GCM encrypted.
CREATE TABLE IF NOT EXISTS social_accounts (
    platform           TEXT PRIMARY KEY CHECK (platform IN ('instagram', 'youtube', 'tiktok')),
    api                TEXT        NOT NULL DEFAULT '',   -- Instagram: instagram (Instagram Login) | facebook
    account_id         TEXT        NOT NULL DEFAULT '',
    username           TEXT        NOT NULL DEFAULT '',
    display_name       TEXT        NOT NULL DEFAULT '',
    avatar_url         TEXT        NOT NULL DEFAULT '',
    access_enc         BYTEA,
    refresh_enc        BYTEA,
    access_expires_at  TIMESTAMPTZ,
    refresh_expires_at TIMESTAMPTZ,
    scopes             TEXT[]      NOT NULL DEFAULT '{}',
    -- YouTube / TikTok: posts from an app that has not passed the platform's
    -- audit come out private. An administrator ticks this after the audit.
    audited            BOOLEAN     NOT NULL DEFAULT false,
    problem            TEXT        NOT NULL DEFAULT '',   -- '' | token_invalid
    last_error         TEXT        NOT NULL DEFAULT '',
    connected_by       BIGINT REFERENCES users(id) ON DELETE SET NULL,
    connected_at       TIMESTAMPTZ,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- OAuth round trips started from the admin (state → who and where).
CREATE TABLE IF NOT EXISTS social_oauth_states (
    state      TEXT PRIMARY KEY,
    platform   TEXT        NOT NULL,
    user_id    BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS social_posts (
    id           BIGSERIAL PRIMARY KEY,
    caption      TEXT        NOT NULL DEFAULT '',
    media        JSONB       NOT NULL DEFAULT '[]',  -- [{kind,url,mime,size,width,height,duration,name}]
    cover_ms     INT         NOT NULL DEFAULT 0,
    match_id     BIGINT REFERENCES matches(id) ON DELETE SET NULL,
    team_id      BIGINT REFERENCES teams(id) ON DELETE SET NULL,
    scheduled_at TIMESTAMPTZ,                        -- NULL = draft
    created_by   BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    files_removed BOOLEAN    NOT NULL DEFAULT false   -- media files deleted 30 days after publishing
);
CREATE INDEX IF NOT EXISTS social_posts_sched_idx ON social_posts (scheduled_at DESC NULLS FIRST, id DESC);
CREATE INDEX IF NOT EXISTS social_posts_match_idx ON social_posts (match_id) WHERE match_id IS NOT NULL;

-- One row per platform of a post.
--   state: draft → scheduled → publishing → published | private | failed
CREATE TABLE IF NOT EXISTS social_targets (
    id           BIGSERIAL PRIMARY KEY,
    post_id      BIGINT      NOT NULL REFERENCES social_posts(id) ON DELETE CASCADE,
    platform     TEXT        NOT NULL CHECK (platform IN ('instagram', 'youtube', 'tiktok')),
    format       TEXT        NOT NULL,
    caption      TEXT,                                -- NULL = the post's caption
    title        TEXT        NOT NULL DEFAULT '',     -- YouTube
    options      JSONB       NOT NULL DEFAULT '{}',
    state        TEXT        NOT NULL DEFAULT 'draft'
                 CHECK (state IN ('draft', 'scheduled', 'publishing', 'published', 'private', 'failed')),
    progress     JSONB       NOT NULL DEFAULT '{}',   -- social.Progress between steps
    attempts     INT         NOT NULL DEFAULT 0,
    next_try_at  TIMESTAMPTZ,
    remote_id    TEXT        NOT NULL DEFAULT '',
    remote_url   TEXT        NOT NULL DEFAULT '',
    error        TEXT        NOT NULL DEFAULT '',
    note         TEXT        NOT NULL DEFAULT '',
    published_at TIMESTAMPTZ,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (post_id, platform)
);
CREATE INDEX IF NOT EXISTS social_targets_queue_idx ON social_targets (platform, next_try_at)
    WHERE state IN ('scheduled', 'publishing');

CREATE TABLE IF NOT EXISTS social_log (
    id       BIGSERIAL PRIMARY KEY,
    post_id  BIGINT      NOT NULL REFERENCES social_posts(id) ON DELETE CASCADE,
    platform TEXT        NOT NULL DEFAULT '',
    level    TEXT        NOT NULL DEFAULT 'info',     -- info | ok | warn | error
    text     TEXT        NOT NULL,
    at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS social_log_post_idx ON social_log (post_id, id DESC);
