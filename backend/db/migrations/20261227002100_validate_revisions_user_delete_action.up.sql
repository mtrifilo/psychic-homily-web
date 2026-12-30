-- Checks the existing revisions against their foreign key to users. Its own
-- migration because the table is the largest of the set. VALIDATE blocks
-- neither reads nor writes on either table.
SET LOCAL lock_timeout = '5s';

ALTER TABLE revisions VALIDATE CONSTRAINT revisions_user_id_fkey;
