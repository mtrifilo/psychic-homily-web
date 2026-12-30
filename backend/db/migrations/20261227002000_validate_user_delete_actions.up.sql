-- Checks the existing rows against the foreign keys to users that were added
-- NOT VALID. VALIDATE blocks neither reads nor writes on either table.
SET LOCAL lock_timeout = '5s';

ALTER TABLE requests VALIDATE CONSTRAINT requests_requester_id_fkey;
ALTER TABLE requests VALIDATE CONSTRAINT requests_fulfiller_id_fkey;
ALTER TABLE entity_tags VALIDATE CONSTRAINT entity_tags_added_by_user_id_fkey;
ALTER TABLE pending_entity_edits VALIDATE CONSTRAINT pending_entity_edits_submitted_by_fkey;
ALTER TABLE pending_entity_edits VALIDATE CONSTRAINT pending_entity_edits_reviewed_by_fkey;
ALTER TABLE comments VALIDATE CONSTRAINT comments_user_id_fkey;
ALTER TABLE comments VALIDATE CONSTRAINT comments_hidden_by_user_id_fkey;
ALTER TABLE entity_requests VALIDATE CONSTRAINT entity_requests_requester_id_fkey;
ALTER TABLE entity_requests VALIDATE CONSTRAINT entity_requests_decided_by_fkey;
ALTER TABLE entity_reports VALIDATE CONSTRAINT entity_reports_reported_by_fkey;
ALTER TABLE entity_reports VALIDATE CONSTRAINT entity_reports_reviewed_by_fkey;
ALTER TABLE tag_votes VALIDATE CONSTRAINT tag_votes_user_id_fkey;
ALTER TABLE artist_relationship_votes VALIDATE CONSTRAINT artist_relationship_votes_user_id_fkey;
ALTER TABLE comment_votes VALIDATE CONSTRAINT comment_votes_user_id_fkey;
ALTER TABLE comment_subscriptions VALIDATE CONSTRAINT comment_subscriptions_user_id_fkey;
ALTER TABLE comment_last_read VALIDATE CONSTRAINT comment_last_read_user_id_fkey;
