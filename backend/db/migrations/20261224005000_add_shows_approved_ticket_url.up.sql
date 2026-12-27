-- The exact ticket link an admin approved for display on a show the site earns
-- nothing from. NULL means no approval.
--
-- A show's submitter can edit ticket_url, and so can the calendar imports, so
-- the trigger drops the approval on every change of the link, whoever writes
-- it. Without it, an approval an admin replaced would come back to life the
-- moment somebody restored the old link.
--
-- ADD COLUMN locks shows against reads and writes until this transaction
-- commits; lock_timeout bounds the wait to acquire that lock.
SET LOCAL lock_timeout = '5s';

ALTER TABLE shows ADD COLUMN approved_ticket_url VARCHAR(500);

CREATE FUNCTION shows_drop_ticket_link_approval() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.approved_ticket_url := NULL;
    RETURN NEW;
END;
$$;

CREATE TRIGGER shows_drop_ticket_link_approval_on_update
BEFORE UPDATE OF ticket_url ON shows
FOR EACH ROW
WHEN (OLD.ticket_url IS DISTINCT FROM NEW.ticket_url)
EXECUTE FUNCTION shows_drop_ticket_link_approval();
