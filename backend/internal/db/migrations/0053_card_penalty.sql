-- Secret card «Penalti»: the operator answers whether the penalty went in.
-- A goal adds a penalty_goal event (+1 on the score), a miss a penalty_missed
-- event; the card remembers the answer and its event so it can be undone.
ALTER TABLE match_cards
    ADD COLUMN IF NOT EXISTS penalty_scored   BOOLEAN,
    ADD COLUMN IF NOT EXISTS penalty_event_id BIGINT REFERENCES match_events(id) ON DELETE SET NULL;
