-- Approving a team application used to copy only a part of the form into the
-- team: the city, the «about» text, the representative's phone, role and email
-- and the staff phones stayed in team_applications and the team page in the
-- admin never showed them. They get their own columns now and the teams that
-- were approved before this migration are filled from their applications.

ALTER TABLE teams
    ADD COLUMN IF NOT EXISTS city          TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS about         TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS manager_role  TEXT NOT NULL DEFAULT '', -- captain | manager | coach | other (rep.role of the form)
    ADD COLUMN IF NOT EXISTS manager_email TEXT NOT NULL DEFAULT '';

ALTER TABLE team_staff
    ADD COLUMN IF NOT EXISTS phone TEXT NOT NULL DEFAULT '';

-- the latest approved application of every team
CREATE TEMP TABLE app_src ON COMMIT DROP AS
SELECT DISTINCT ON (a.team_id) a.team_id, a.team, a.rep, a.staff
  FROM team_applications a
 WHERE a.status = 'approved' AND a.team_id IS NOT NULL
 ORDER BY a.team_id, a.decided_at DESC NULLS LAST, a.id DESC;

-- only empty fields are filled: whatever the admin typed by hand stays
UPDATE teams t SET
       city          = CASE WHEN t.city = '' THEN coalesce(s.team->>'city', '') ELSE t.city END,
       about         = CASE WHEN t.about = '' THEN coalesce(s.team->>'about', '') ELSE t.about END,
       manager_role  = CASE WHEN t.manager_role = '' THEN coalesce(s.rep->>'role', '') ELSE t.manager_role END,
       manager_email = CASE WHEN t.manager_email = '' THEN coalesce(s.rep->>'email', '') ELSE t.manager_email END
  FROM app_src s
 WHERE s.team_id = t.id;

-- the manager's phone is what the media bot links by, so it is written in the
-- same normalized form as auth.NormalizePhone (digits, 9 digits → 998…) and
-- only when the team has no manager yet
WITH p AS (
    SELECT s.team_id, coalesce(s.rep->>'name', '') AS name,
           regexp_replace(coalesce(s.rep->>'phone', ''), '\D', '', 'g') AS d
      FROM app_src s
), n AS (
    SELECT team_id, name, CASE WHEN length(d) = 9 THEN '998' || d ELSE d END AS phone FROM p
)
UPDATE teams t SET manager_name = left(n.name, 80), manager_phone = n.phone
  FROM n
 WHERE n.team_id = t.id AND t.manager_phone = '' AND length(n.phone) BETWEEN 10 AND 15;

-- staff rows were created in the order of the form (ord = position + 1)
UPDATE team_staff st SET phone = left(e.v->>'phone', 32)
  FROM app_src s, jsonb_array_elements(s.staff) WITH ORDINALITY AS e(v, i)
 WHERE st.team_id = s.team_id AND st.ord = e.i AND st.phone = ''
   AND st.full_name = btrim(coalesce(e.v->>'first_name', '') || ' ' || coalesce(e.v->>'last_name', ''))
   AND coalesce(e.v->>'phone', '') <> '';
