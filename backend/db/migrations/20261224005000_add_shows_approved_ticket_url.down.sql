-- Rollback loses every approval. Roll the app back first: a server built with
-- this column in db/schema_assertion.go refuses to boot without it.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS shows_drop_ticket_link_approval_on_update ON shows;
DROP FUNCTION IF EXISTS shows_drop_ticket_link_approval();
ALTER TABLE shows DROP COLUMN IF EXISTS approved_ticket_url;
