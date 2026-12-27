-- Drops only the view: the marks it reads stay.
SET LOCAL lock_timeout = '5s';

DROP VIEW festival_artists_not_cancelled;
