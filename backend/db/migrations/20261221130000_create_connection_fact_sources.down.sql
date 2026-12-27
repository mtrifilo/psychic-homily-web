-- Undoes 20261221130000 only. The tables and columns that reference this one
-- are dropped by the later migrations' downs, which run first. Dropping the
-- table takes an ACCESS EXCLUSIVE lock on it alone; lock_timeout bounds the
-- wait for it.
SET LOCAL lock_timeout = '5s';

DROP TABLE IF EXISTS connection_fact_sources;
