-- Undoes 20261227003000. The trigger that calls the function is dropped by the
-- next migration's down, which runs first. Account facts are deleted so the
-- narrowed CHECK can be added; pages waiting on one keep the old content until
-- their own cache lifetime ends, and running the up again does not bring the
-- facts back.
SET LOCAL lock_timeout = '5s';

DROP FUNCTION IF EXISTS page_refresh_enqueue_account();

DELETE FROM page_refresh_queue WHERE entity_type = 'user';

ALTER TABLE page_refresh_queue
    DROP CONSTRAINT IF EXISTS page_refresh_queue_entity_type_check,
    ADD CONSTRAINT page_refresh_queue_entity_type_check
        CHECK (entity_type IN ('release', 'artist', 'label'));
