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

// TestEpisodeByDateOrderSQL pins the by-date ORDER BY's shape: the
// latest-first keys with exactly one key between the not-yet-started sink and
// the air window, no bind placeholders, and every episode column qualified by
// the alias (an unqualified id inside the plays subquery would bind to
// radio_plays.id).
func TestEpisodeByDateOrderSQL(t *testing.T) {
	for _, alias := range []string{"radio_episodes", "w"} {
		prefix := alias + "."
		got := episodeByDateOrderSQL(alias)
		if strings.Contains(got, "?") {
			t.Errorf("episodeByDateOrderSQL(%q): want 0 bind placeholders, got %q", alias, got)
		}
		head := episodeDayAndSinkOrderSQL(prefix) + ", "
		tail := ", " + episodeWindowOrderSQL(prefix)
		if !strings.HasPrefix(got, head) || !strings.HasSuffix(got, tail) {
			t.Fatalf("episodeByDateOrderSQL(%q): want the latest-first keys around one extra key, got %q", alias, got)
		}
		if episodeLatestFirstOrderSQL(prefix) != head[:len(head)-2]+tail {
			t.Errorf("episodeByDateOrderSQL(%q): its outer keys drifted from episodeLatestFirstOrderSQL", alias)
		}
		middle := strings.TrimSuffix(strings.TrimPrefix(got, head), tail)
		if !strings.Contains(middle, "stored_play.episode_id = "+prefix+"id") {
			t.Errorf("episodeByDateOrderSQL(%q): plays subquery must correlate on %sid: %q", alias, prefix, middle)
		}
		for _, col := range []string{"starts_at", "ends_at"} {
			if strings.Count(middle, col) != strings.Count(middle, prefix+col) {
				t.Errorf("episodeByDateOrderSQL(%q): an unqualified %s slipped through: %q", alias, col, middle)
			}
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
