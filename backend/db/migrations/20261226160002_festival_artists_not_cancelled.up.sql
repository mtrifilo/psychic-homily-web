-- The lineup rows that nothing cancels: not the act, its day or its edition.
-- Every read that counts or compares appearances takes its rows from here, so
-- the rule has one home. Reads that list a lineup use festival_artists.
--
-- Creating a view locks the tables it reads no more strongly than a SELECT.
SET LOCAL lock_timeout = '5s';

CREATE VIEW festival_artists_not_cancelled AS
SELECT fa.id, fa.festival_id, fa.artist_id, fa.billing_tier, fa.position, fa.day_date
FROM festival_artists fa
JOIN festivals f ON f.id = fa.festival_id
WHERE fa.cancelled_source_url IS NULL
  AND f.status <> 'cancelled'
  AND NOT EXISTS (
        SELECT 1 FROM festival_cancelled_days d
        WHERE d.festival_id = fa.festival_id AND d.day_date = fa.day_date
      );
