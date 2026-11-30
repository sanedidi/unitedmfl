-- Media reja v2: several templates, a template per group plan, tasks of one
-- team only ("maxsus") and template tasks edited by hand.

-- a template: its tasks are media_template_items; cycle_days is how long the
-- cycle is (D−(cycle_days−1) … D, D = the final day)
CREATE TABLE IF NOT EXISTS media_templates (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT    NOT NULL,
    note       TEXT    NOT NULL DEFAULT '',
    cycle_days INT     NOT NULL DEFAULT 11,
    is_default BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT media_templates_name_len CHECK (char_length(name) BETWEEN 1 AND 60),
    CONSTRAINT media_templates_cycle CHECK (cycle_days BETWEEN 1 AND 60)
);
-- at most one default template
CREATE UNIQUE INDEX IF NOT EXISTS media_templates_default_key ON media_templates (is_default) WHERE is_default;

-- the template that existed so far becomes the default one
INSERT INTO media_templates (name, note, cycle_days, is_default)
SELECT 'Asosiy — 2-mavsum', 'Google Sheets jadvalidagi 11 kunlik sikl',
       greatest(11, 1 - coalesce((SELECT min(o) FROM media_template_items, unnest(offsets) AS o), 0)), true
WHERE NOT EXISTS (SELECT 1 FROM media_templates);

ALTER TABLE media_template_items ADD COLUMN IF NOT EXISTS template_id BIGINT REFERENCES media_templates(id) ON DELETE CASCADE;
UPDATE media_template_items SET template_id = (SELECT id FROM media_templates WHERE is_default) WHERE template_id IS NULL;
ALTER TABLE media_template_items ALTER COLUMN template_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS media_template_items_tpl_idx ON media_template_items (template_id, ord);

ALTER TABLE media_plans ADD COLUMN IF NOT EXISTS template_id BIGINT REFERENCES media_templates(id) ON DELETE RESTRICT;
UPDATE media_plans SET template_id = (SELECT id FROM media_templates WHERE is_default) WHERE template_id IS NULL;
ALTER TABLE media_plans ALTER COLUMN template_id SET NOT NULL;

-- custom: added to this team by hand, the template never touches it.
-- edited: fields of a template task changed by hand; a template update leaves them.
ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS custom BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE media_tasks ADD COLUMN IF NOT EXISTS edited TEXT[] NOT NULL DEFAULT '{}';

-- template tasks the admin deleted from one team: syncing does not bring them back
CREATE TABLE IF NOT EXISTS media_task_skips (
    plan_id BIGINT NOT NULL REFERENCES media_plans(id) ON DELETE CASCADE,
    team_id BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    item_id BIGINT NOT NULL REFERENCES media_template_items(id) ON DELETE CASCADE,
    PRIMARY KEY (plan_id, team_id, item_id)
);
