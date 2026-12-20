-- Store how each registered source is really fetched, and why its last
-- refresh failed, on its source_configs row.
--
-- fetch_kind names the fetch method in lower case (a-z, 0-9, _ and -). It is
-- free text here on purpose: kinds will change as feeds are measured, so no
-- CHECK constraint pins it, and no list of known kinds is kept anywhere yet.
--
-- fetch_config is a JSON object whose shape depends on fetch_kind. It is
-- opaque to the server, which checks only that it is an object and bounds its
-- size. It may hold a value a venue's public page hands to every browser; it
-- must never hold a private credential.
--
-- recipe_checked_at is when the recipe was last written, which is when someone
-- last confirmed it works.
--
-- last_failure_reason is the reason given with the most recent failed refresh;
-- a successful refresh clears it together with consecutive_failures.
--
-- Every column is nullable with no default, so the ALTER rewrites nothing and
-- holds its ACCESS EXCLUSIVE lock only briefly; lock_timeout bounds the wait.
SET LOCAL lock_timeout = '5s';

ALTER TABLE source_configs
    ADD COLUMN fetch_kind TEXT,
    ADD COLUMN fetch_config JSONB,
    ADD COLUMN recipe_checked_at TIMESTAMPTZ,
    ADD COLUMN last_failure_reason TEXT;
