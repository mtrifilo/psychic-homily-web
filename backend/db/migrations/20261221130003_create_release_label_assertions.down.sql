-- Undoes 20261221130003. Dropping the table also drops its foreign keys, which
-- locks release_labels, users and connection_fact_sources; lock_timeout bounds
-- each wait.
SET LOCAL lock_timeout = '5s';

DROP TABLE IF EXISTS release_label_assertions;
