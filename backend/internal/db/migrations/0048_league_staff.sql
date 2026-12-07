-- Liga jamoasi («Kontent» → «Liga jamoasi»): the people behind the league —
-- leadership, organisers, media team — shown on the site's /jamoamiz page.
-- The admin creates the groups and the people; both have a «Saytda ko‘rsatish»
-- switch. Roles, bios and group names are kept in Uzbek and Russian.
CREATE TABLE IF NOT EXISTS staff_groups (
    id         BIGSERIAL   PRIMARY KEY,
    name       TEXT        NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 60),
    name_ru    TEXT        NOT NULL DEFAULT '',
    -- large: wide cards two per row (leadership); normal: the usual grid
    card_size  TEXT        NOT NULL DEFAULT 'normal' CHECK (card_size IN ('large', 'normal')),
    is_active  BOOLEAN     NOT NULL DEFAULT true,
    ord        INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS staff_groups_ord ON staff_groups (ord, id);

CREATE TABLE IF NOT EXISTS league_staff (
    id         BIGSERIAL   PRIMARY KEY,
    -- a group that still has people cannot be deleted
    group_id   BIGINT      NOT NULL REFERENCES staff_groups (id) ON DELETE RESTRICT,
    full_name  TEXT        NOT NULL CHECK (char_length(btrim(full_name)) BETWEEN 1 AND 80),
    role       TEXT        NOT NULL DEFAULT '',
    role_ru    TEXT        NOT NULL DEFAULT '',
    bio        TEXT        NOT NULL DEFAULT '',
    bio_ru     TEXT        NOT NULL DEFAULT '',
    photo_url  TEXT        NOT NULL DEFAULT '',
    instagram  TEXT        NOT NULL DEFAULT '', -- username without @
    telegram   TEXT        NOT NULL DEFAULT '', -- username without @
    is_active  BOOLEAN     NOT NULL DEFAULT true,
    ord        INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS league_staff_group ON league_staff (group_id, ord, id);

-- starting groups; the admin renames, hides or adds more
INSERT INTO staff_groups (name, name_ru, card_size, ord)
SELECT * FROM (VALUES ('Rahbariyat', 'Руководство', 'large', 1),
                      ('Tashkiliy jamoa', 'Организаторы', 'normal', 2),
                      ('Media jamoa', 'Медиа-команда', 'normal', 3)) v(name, name_ru, card_size, ord)
WHERE NOT EXISTS (SELECT 1 FROM staff_groups);

-- roles that manage Hamkorlar get the new page with the same actions
INSERT INTO role_permissions (role_id, perm)
SELECT role_id, 'staff:' || split_part(perm, ':', 2) FROM role_permissions WHERE perm LIKE 'partners:%'
ON CONFLICT DO NOTHING;
