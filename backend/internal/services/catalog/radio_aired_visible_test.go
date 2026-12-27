package catalog

import (
	"strings"
	"testing"
)

// TestAiredEpisodeVisibleSQL pins the shared air-window predicate's shape (PSY-1285):
// exactly one bind placeholder (the "now" instant) and the prefix interpolated onto
// every column, so the call sites can keep binding exactly one arg and qualify columns
// correctly in a joined query. A drift here (an extra ?, or a dropped prefix) would
// silently misbind or reference the wrong table.
func TestAiredEpisodeVisibleSQL(t *testing.T) {
	for _, prefix := range []string{"", "re."} {
		got := airedEpisodeVisibleSQL(prefix)
		if n := strings.Count(got, "?"); n != 1 {
			t.Errorf("airedEpisodeVisibleSQL(%q): want exactly 1 bind placeholder, got %d in %q", prefix, n, got)
		}
		if !strings.Contains(got, prefix+"starts_at") || !strings.Contains(got, prefix+"play_count") {
			t.Errorf("airedEpisodeVisibleSQL(%q): missing prefix-qualified columns in %q", prefix, got)
		}
		// For a non-empty prefix, every column reference must carry it — a bare column
		// would be ambiguous in the joined feed query (radio_episodes + radio_shows +
		// radio_stations). (The check is vacuous for the empty prefix, so only assert it
		// when a prefix is set.)
		if prefix != "" && (strings.Count(got, "starts_at") != strings.Count(got, prefix+"starts_at") ||
			strings.Count(got, "play_count") != strings.Count(got, prefix+"play_count")) {
			t.Errorf("airedEpisodeVisibleSQL(%q): an unqualified column slipped through: %q", prefix, got)
		}
	}
}

// TestEpisodeLatestFirstOrderSQL pins the shared ORDER BY builder's shape
// (PSY-1297): zero bind placeholders (call sites pass it straight to Order())
// and the prefix interpolated onto every column so the joined feed query stays
// unambiguous. A drift here (an accidental ?, or a dropped prefix) would
// misbind args or reference the wrong table at runtime only.
func TestEpisodeLatestFirstOrderSQL(t *testing.T) {
	for _, prefix := range []string{"", "re."} {
		got := episodeLatestFirstOrderSQL(prefix)
		if strings.Contains(got, "?") {
			t.Errorf("episodeLatestFirstOrderSQL(%q): want 0 bind placeholders, got %q", prefix, got)
		}
		for _, col := range []string{"air_date", "starts_at", "id"} {
			if !strings.Contains(got, prefix+col) {
				t.Errorf("episodeLatestFirstOrderSQL(%q): missing prefix-qualified %s in %q", prefix, col, got)
			}
		}
		if prefix != "" && (strings.Count(got, "air_date") != strings.Count(got, prefix+"air_date") ||
			strings.Count(got, "starts_at") != strings.Count(got, prefix+"starts_at") ||
			strings.Count(got, "id ") != strings.Count(got, prefix+"id ")) {
			t.Errorf("episodeLatestFirstOrderSQL(%q): an unqualified column slipped through: %q", prefix, got)
		}
		if !strings.Contains(got, "NULLS LAST") {
			t.Errorf("episodeLatestFirstOrderSQL(%q): NULLS LAST is load-bearing (Postgres DESC default is NULLS FIRST): %q", prefix, got)
		}
	}
	if got, want := episodeLatestFirstOrderSQL("re."),
		"re.air_date DESC, CASE WHEN re.starts_at > now() THEN 1 ELSE 0 END, re.starts_at DESC NULLS LAST, re.id DESC"; got != want {
		t.Errorf("episodeLatestFirstOrderSQL(\"re.\") = %q, want %q", got, want)
	}
}

// TestEpisodeByDateOrderSQL pins the by-date ORDER BY exactly: the
// latest-first keys with the empty-and-not-on-air key after the
// not-yet-started sink and the stored-plays key after the start, no bind
// placeholders, and every episode column qualified by the alias (an
// unqualified id inside a plays subquery would bind to radio_plays.id).
func TestEpisodeByDateOrderSQL(t *testing.T) {
	hasPlays := "EXISTS (SELECT 1 FROM radio_plays stored_play WHERE stored_play.episode_id = w.id)"
	want := "w.air_date DESC, " +
		"CASE WHEN w.starts_at > now() THEN 1 ELSE 0 END, " +
		"CASE WHEN NOT " + hasPlays + " AND NOT (w.starts_at IS NOT NULL AND w.starts_at <= now() AND w.ends_at IS NOT NULL AND now() <= w.ends_at) THEN 1 ELSE 0 END, " +
		"w.starts_at DESC NULLS LAST, " +
		"CASE WHEN " + hasPlays + " THEN 0 ELSE 1 END, " +
		"w.id DESC"
	if got := episodeByDateOrderSQL("w"); got != want {
		t.Errorf("episodeByDateOrderSQL(\"w\") =\n%q\nwant\n%q", got, want)
	}

	got := episodeByDateOrderSQL("radio_episodes")
	if strings.Contains(got, "?") {
		t.Errorf("episodeByDateOrderSQL: want 0 bind placeholders, got %q", got)
	}
	if n := strings.Count(got, "stored_play.episode_id = radio_episodes.id"); n != 2 {
		t.Errorf("episodeByDateOrderSQL: want both plays keys correlated on radio_episodes.id, got %d in %q", n, got)
	}
	for _, col := range []string{"air_date", "starts_at", "ends_at"} {
		if strings.Count(got, col) != strings.Count(got, "radio_episodes."+col) {
			t.Errorf("episodeByDateOrderSQL: an unqualified %s slipped through: %q", col, got)
		}
	}
}

// TestEpisodeByDateOrderSQL_RejectsNonIdentifierAlias pins that an empty
// alias (which would leave the plays subquery's id unqualified) and a
// dotted prefix both panic instead of producing broken SQL.
func TestEpisodeByDateOrderSQL_RejectsNonIdentifierAlias(t *testing.T) {
	for _, alias := range []string{"", "re.", "w.id", "w; DROP TABLE x"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("episodeByDateOrderSQL(%q): want a panic", alias)
				}
			}()
			_ = episodeByDateOrderSQL(alias)
		}()
	}
}
