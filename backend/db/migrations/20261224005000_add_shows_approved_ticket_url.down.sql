-- Rollback loses every approval. Roll the app back first: a server built with
-- this column in db/schema_assertion.go refuses to boot without it.
ALTER TABLE shows DROP COLUMN IF EXISTS approved_ticket_url;
