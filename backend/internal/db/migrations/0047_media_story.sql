-- Media reja: Stories tasks. A template task (or a task of one team) may say
-- the team must post an Instagram story, not a post. The manager sends the
-- story link when it is up (story_at), and 18 hours later a screenshot of the
-- story through the bot; the moderator checks the screenshot.
ALTER TABLE media_template_items ADD COLUMN IF NOT EXISTS story BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS story BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS story_at TIMESTAMPTZ;           -- the story link came
ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS shot_url TEXT NOT NULL DEFAULT ''; -- the screenshot on our server
ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS shot_file TEXT NOT NULL DEFAULT ''; -- its Telegram file id (media bot)
ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS shot_at TIMESTAMPTZ;
ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS shot_asked_at TIMESTAMPTZ;       -- the bot asked for the screenshot

-- 'story': the story is up, the screenshot is still to come
ALTER TABLE media_tasks DROP CONSTRAINT IF EXISTS media_tasks_status_check;
ALTER TABLE media_tasks ADD CONSTRAINT media_tasks_status_check CHECK (status IN ('todo','story','review','done','returned'));

-- outbox messages may carry a photo (the screenshot for moderators)
ALTER TABLE media_outbox ADD COLUMN IF NOT EXISTS photo TEXT NOT NULL DEFAULT '';
