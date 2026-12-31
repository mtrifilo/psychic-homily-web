-- New signings in the followed-label roundup.
--
-- labels.back_catalogue_checked_on: the day we last found the label's back
-- catalogue complete here, set by an admin and NULL until then. Without it an
-- artist's first record on the label may only be the first one that we have, so
-- nothing on that label is called a signing. It is ours alone: no public answer
-- carries it. It goes with its label, and no merge of labels exists that would
-- have to choose between two.
--
-- label_release_alert_batch.signing: whether the roundup told of the record as
-- the artist's first album or EP on the label. The flush decides it once, when it
-- delivers the week, so that a delivered row does not change its mind when more of
-- the catalogue arrives. FALSE for every row delivered before.
--
-- label_release_alert_batch.credits_incomplete: the record is credited to artists
-- whom we do not have too, so its credits here do not show that it is one artist's
-- alone, and it is no signing. Written when the row accrues.
--
-- All are changes of the catalog tables only, without a rewrite. Bounded so a
-- manual run outside the boot runner cannot queue every read of labels behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE labels
    ADD COLUMN back_catalogue_checked_on DATE;

ALTER TABLE label_release_alert_batch
    ADD COLUMN signing BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN credits_incomplete BOOLEAN NOT NULL DEFAULT FALSE;
