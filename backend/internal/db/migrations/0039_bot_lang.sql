-- Telegram bots: the interface language each chat picked at /start (or /lang).
-- Chats without a row get Uzbek.
CREATE TABLE IF NOT EXISTS tg_bot_lang (
    bot_id     BIGINT      NOT NULL,
    chat_id    BIGINT      NOT NULL,
    lang       TEXT        NOT NULL CHECK (lang IN ('uz', 'ru')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_id, chat_id)
);

-- Media reja outbox: the same message in Russian for chats that picked it.
ALTER TABLE media_outbox ADD COLUMN IF NOT EXISTS text_ru    TEXT  NOT NULL DEFAULT '';
ALTER TABLE media_outbox ADD COLUMN IF NOT EXISTS buttons_ru JSONB NOT NULL DEFAULT '[]';
