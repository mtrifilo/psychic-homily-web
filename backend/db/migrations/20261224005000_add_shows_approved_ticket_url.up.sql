-- The exact ticket link an admin approved for display on a show the site earns
-- nothing from. The page links a show's ticket_url only while the two are
-- equal, so any writer that changes ticket_url withdraws the approval without
-- having to know this column exists. NULL means never approved.
ALTER TABLE shows ADD COLUMN approved_ticket_url VARCHAR(500);
