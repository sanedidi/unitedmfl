-- Media reja: «👀 Ko‘rdik» — the team manager confirms in the bot that the team
-- saw a notification (evening / morning / overdue reminder, a new task).
-- One row per task, notification kind and Telegram account.
CREATE TABLE IF NOT EXISTS media_task_seen (
    task_id    BIGINT NOT NULL REFERENCES media_tasks(id) ON DELETE CASCADE,
    kind       TEXT   NOT NULL,
    tg_user_id BIGINT NOT NULL,
    name       TEXT   NOT NULL DEFAULT '',
    at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, kind, tg_user_id)
);
