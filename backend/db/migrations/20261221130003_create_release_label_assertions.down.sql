-- Undoes 20261221130003. Dropping the table also drops its foreign keys, which
-- takes an ACCESS EXCLUSIVE lock on release_labels, users and
-- connection_fact_sources until the file commits: while it waits, every new
-- read of users queues behind it. lock_timeout bounds each wait at 5 s.
SET LOCAL lock_timeout = '5s';

DROP TABLE IF EXISTS release_label_assertions;
