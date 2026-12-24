-- Daily totals of what visitors do on the site: tickets, music, shares,
-- calendars and links out to Bandcamp or Spotify.
--
-- Totals only: no account, address, path or link target. Both CHECK lists are
-- the whole vocabulary (services/visitoractions), so a day has at most one row
-- per action, page and signed-in state however many requests arrive. The page
-- list is signup_step_counts_source_check's, so the two tables compare.
CREATE TABLE visitor_action_counts (
    day       DATE    NOT NULL,
    action    TEXT    NOT NULL,
    page      TEXT    NOT NULL,
    signed_in BOOLEAN NOT NULL,
    count     BIGINT  NOT NULL,
    PRIMARY KEY (day, action, page, signed_in),
    CONSTRAINT visitor_action_counts_action_check
        CHECK (action IN ('ticket_click', 'music_play', 'share', 'calendar_add', 'listen_link_click')),
    CONSTRAINT visitor_action_counts_page_check
        CHECK (page IN ('show', 'artist', 'venue', 'release', 'scene', 'home', 'other', 'unknown'))
);

COMMENT ON TABLE visitor_action_counts IS
    'Daily totals of visitor actions by kind of page. Admin accounts are not counted. No account, address, path or link target is stored.';
COMMENT ON COLUMN visitor_action_counts.day IS 'The UTC calendar day the action happened on.';
COMMENT ON COLUMN visitor_action_counts.signed_in IS 'Whether the request carried a valid session, as the server checked it.';
