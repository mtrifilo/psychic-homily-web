ALTER TABLE festivals DROP COLUMN IF EXISTS lineup_order;

ALTER TABLE festival_artists DROP CONSTRAINT IF EXISTS festival_artists_billing_tier_check;

ALTER TABLE festival_artists ALTER COLUMN billing_tier SET DEFAULT 'mid_card';

-- A row someone has since re-levelled (for example to headliner) keeps the
-- newer value; only rows still not_stated get their old level back.
UPDATE festival_artists fa
SET billing_tier = b.billing_tier
FROM festival_artist_billing_tier_backup b
WHERE b.festival_artist_id = fa.id
  AND fa.billing_tier = 'not_stated';

-- Rows added after the up migration have no earlier level; the old schema's
-- default was mid_card.
UPDATE festival_artists
SET billing_tier = 'mid_card'
WHERE billing_tier = 'not_stated';

DROP TABLE IF EXISTS festival_artist_billing_tier_backup;
