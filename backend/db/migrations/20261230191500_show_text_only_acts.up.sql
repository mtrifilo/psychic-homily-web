-- A show's bill can name a performer as text, with no artist behind it, and a
-- show can say what kind of night it is.
--
-- The names live in their own table. show_artists keeps one meaning, "this
-- artist plays this show", so a query that reads only show_artists stays correct
-- without knowing about text names, and the duplicate keys derived from it do
-- not change.
--
-- act_name and act_kind are the source's words; act_kind is NULL when the source
-- states none. position is the act's 0-based place on the WHOLE bill, artists
-- included: a reader inserts the text names into the ordered artists at their
-- positions, lowest first. show_artists.position still counts artists only.
--
-- shows.night_kind is the source's words for the night ("dance party"), or NULL.
--
-- The foreign key and the new column lock the shows table for a moment.
-- lock_timeout bounds the wait for that lock, so a long-running transaction
-- fails this migration instead of queueing the table's later reads and writes
-- behind it.
SET LOCAL lock_timeout = '5s';

CREATE TABLE show_text_acts (
    id BIGSERIAL PRIMARY KEY,
    show_id BIGINT NOT NULL REFERENCES shows (id) ON DELETE CASCADE,
    act_name VARCHAR(255) NOT NULL,
    act_kind VARCHAR(255),
    position INTEGER NOT NULL,
    CONSTRAINT show_text_acts_name_check CHECK (btrim(act_name) <> ''),
    CONSTRAINT show_text_acts_kind_check CHECK (btrim(act_kind) <> ''),
    CONSTRAINT show_text_acts_position_check CHECK (position >= 0)
);

-- One row per name on a bill, whatever its case. Also the index that finds a
-- show's text names.
CREATE UNIQUE INDEX show_text_acts_show_name_key
    ON show_text_acts (show_id, LOWER(act_name));

ALTER TABLE shows
    ADD COLUMN night_kind VARCHAR(255),
    ADD CONSTRAINT shows_night_kind_check CHECK (btrim(night_kind) <> '');
