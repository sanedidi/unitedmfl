-- Seat picker on the site can be switched off per match (off: the buyer only
-- picks the ticket kind, seats are free or assigned automatically).
-- draw_no: short ticket number inside one match (1, 2, 3…) for prize draws.
ALTER TABLE ticket_sales ADD COLUMN IF NOT EXISTS seat_select boolean NOT NULL DEFAULT false;
ALTER TABLE ticket_sales ADD COLUMN IF NOT EXISTS draw_seq integer NOT NULL DEFAULT 0;
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS draw_no integer;

WITH n AS (SELECT id, row_number() OVER (PARTITION BY sale_id ORDER BY id) AS rn FROM tickets)
UPDATE tickets t SET draw_no = n.rn FROM n WHERE t.id = n.id AND t.draw_no IS NULL;
UPDATE ticket_sales s SET draw_seq = COALESCE((SELECT max(draw_no) FROM tickets WHERE sale_id = s.id), 0);
CREATE UNIQUE INDEX IF NOT EXISTS tickets_sale_draw_no ON tickets(sale_id, draw_no);
