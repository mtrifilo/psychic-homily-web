-- Dropping the table loses every recorded day, and no other table holds them.
-- It also drops the foreign key, which takes an ACCESS EXCLUSIVE lock on users
-- until the file commits: while it waits, every new read of users queues
-- behind it. lock_timeout bounds the wait at 5 s.
SET LOCAL lock_timeout = '5s';

DROP TABLE IF EXISTS user_active_days;
