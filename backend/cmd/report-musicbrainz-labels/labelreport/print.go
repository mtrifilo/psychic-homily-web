package labelreport

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
)

// printable replaces control characters, which carry terminal escapes, and
// the bidirectional embedding, override and isolate characters, which reorder
// a line, with U+FFFD. Every other character, such as an ideographic or
// no-break space or a zero-width joiner in a label name, is kept.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cc, r) || (r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069') {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// Print writes the report for a person to read. The JSON holds everything
// Print leaves out. Text that came from MusicBrainz is printed through
// printable or %q.
func Print(w io.Writer, r Report) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	run := r.Run
	rerunSendsFailed, remainingNote := "a rerun with the same --cache-dir sends for them again", "a rerun also retries the failed ones"
	if RerunMayWalkOtherArtists(run) {
		rerunSendsFailed = fmt.Sprintf("in next-show order a rerun sends for them only if they are still among its first %d artists", run.ArtistLimit)
		remainingNote = "in next-show order a rerun may walk other artists"
	}

	if run.Download != nil {
		rerunSendsFailed, remainingNote = "the download does not have their ids, so a rerun with it changes nothing", "a run over a download reaches every one"
	}

	p("=== MusicBrainz album labels: report (nothing written to the database) ===\n")
	p("Database:        %s\nMusicBrainz API: %s\n", printable(run.Database), printable(run.MusicBrainzAPI))
	if r.Partial {
		p("\nPARTIAL REPORT: it covers %d of %d artists with a MusicBrainz id, and only their albums; %d of those albums were not looked up.\n",
			len(run.CoveredArtistIDs), run.ArtistsWithMBID, r.Albums.NotLookedUp)
	} else {
		p("\nReaches all %d artists with a MusicBrainz id and their albums.\n", run.ArtistsWithMBID)
	}
	if run.ArtistOrder == OrderByNextShow && run.NextShowRankedAt != nil {
		p("Walked in next-show order, ranked against the shows as of %s (the database's time at its read).\n", run.NextShowRankedAt.UTC().Format(time.RFC3339))
	}
	if r.LookupsFailed {
		p("LOOKUPS FAILED: %d artist browses and %d album browses failed (listed in the JSON); %s.\n",
			len(run.ArtistsFailed), run.AlbumBrowsesFailed, rerunSendsFailed)
	}
	if n := len(run.CoveredArtistIDs); n > 0 {
		if run.ArtistOrder == OrderByNextShow {
			upcoming := ""
			if run.ArtistsWithUpcomingShow != nil && run.CoveredArtistsWithUpcomingShow != nil {
				upcoming = fmt.Sprintf(" (with an upcoming show: %d of the %d artists that have one)", *run.CoveredArtistsWithUpcomingShow, *run.ArtistsWithUpcomingShow)
			}
			p("Artists covered, walked by next show: %d%s: browsed %d, browse failed %d, invalid id %d\n",
				n, upcoming, run.ArtistsDone, len(run.ArtistsFailed), len(run.ArtistsBadMBID))
		} else {
			p("Artists covered, walked by id: %d (first id %d, last id %d): browsed %d, browse failed %d, invalid id %d\n",
				n, run.CoveredArtistIDs[0], run.CoveredArtistIDs[n-1], run.ArtistsDone, len(run.ArtistsFailed), len(run.ArtistsBadMBID))
		}
		p("An album is taken from the artist browses when they returned any pressing of it; otherwise its release group is browsed.\n")
	}
	if run.Stopped {
		p("STOPPED: %s\n", printable(run.StopReason))
	}
	if run.AlbumsWithoutBrowsableArtist > 0 {
		p("Albums with a release group id but no credited artist with a MusicBrainz id (no run covers them): %d\n", run.AlbumsWithoutBrowsableArtist)
	}

	p("\n1. Requests\n")
	p("   HTTP requests sent:          %d (%.0f s)\n", run.HTTPRequests, run.DurationSeconds)
	p("   Pages fetched:               %d\n", run.PagesFetched)
	p("   Pages served from cache:     %d\n", run.PagesFromCache)
	p("   Declined by MusicBrainz:     %d\n", run.Declines)
	p("   Retries begun after a decline: %d\n", run.Retries)
	if d := run.Download; d != nil {
		p("   Read from a MusicBrainz download exported %s; nothing is sent, and a browse below is a look into it\n", d.ExportedAt.UTC().Format(time.RFC3339))
		p("   Merged ids followed:         %d artists, %d release groups\n", d.MergedArtistIDs, d.MergedReleaseGroupIDs)
	} else {
		p("   Pace:                        at least %g s between request starts\n", run.PaceSeconds)
	}
	p("   First tries sent:            %d, declined %d\n", run.FirstTriesSent, run.FirstTriesDeclined)
	p("   Retries sent:                %d, declined %d\n", run.RetriesSent, run.RetriesDeclined)
	if unsent := run.Retries - run.RetriesSent; unsent > 0 {
		p("   Retries never sent:          %d (counted as begun above; the run was stopped, or MusicBrainz asked for a pause, while they waited)\n", unsent)
	}
	p("   Artists done:                %d (truncated at the page bound: %d)\n", run.ArtistsDone, len(run.ArtistsTruncated))
	p("   Artist browses failed:       %d\n", len(run.ArtistsFailed))
	p("   Artists with an invalid id:  %d\n", len(run.ArtistsBadMBID))
	p("   Artists remaining:           %d (within the limit, not reached; %s)\n", run.ArtistsRemaining, remainingNote)
	p("   Artists past --limit:        %d\n", run.ArtistsBeyondLimit)
	if run.ArtistsNotInEarlierReport > 0 {
		p("   Artists the earlier report did not cover: %d\n", run.ArtistsNotInEarlierReport)
	}
	p("   Releases with no release group: %d\n", run.ReleasesWithoutReleaseGroup)
	p("   Album browses needed:        %d (done %d, failed %d, truncated %d)\n",
		run.AlbumBrowsesNeeded, run.AlbumBrowsesDone, run.AlbumBrowsesFailed, len(run.AlbumBrowsesTruncated))
	p("   Albums with an invalid release group id: %d\n", run.AlbumsWithInvalidReleaseGroupID)
	p("   Browses sent for again after their pages disagreed: %d\n", run.BrowsesRefetched)

	a := r.Albums
	p("\n2. Albums of ours covered: %d\n", a.Covered)
	p("   With at least one label:     %d\n", a.WithLabel)
	p("     of those, only bracketed placeholders such as [no label]: %d\n", a.WithOnlyBracketedLabels)
	p("   Found, with no label:        %d\n", a.WithoutLabel)
	p("   Not found at MusicBrainz:    %d\n", a.NotFound)
	p("   Lookup failed:               %d\n", a.Failed)
	p("   Not looked up:               %d\n", a.NotLookedUp)
	p("   Found by an artist browse:   %d; by an album browse: %d\n", a.FoundByArtistBrowse, a.FoundByAlbumBrowse)
	p("     found by an artist browse, though it may lack pressings crediting only another of its artists: %d\n", a.FoundByArtistBrowseThatMayLackPressings)
	p("       of those, one of its artists was not browsed whole: %d\n", a.FoundByArtistBrowseWithArtistNotBrowsedWhole)
	p("       of those, it also credits an artist with no MusicBrainz id: %d\n", a.FoundByArtistBrowseCreditingArtistWithoutMBID)
	p("   Already carrying a label here: %d\n", a.AlreadyLabelledHere)

	p("\n3. Distinct MusicBrainz labels found: %d\n", r.DistinctLabels)
	printCounts(w, r.LabelsByType)

	p("\n4. Labels by how many of our artists they connect\n")
	printCounts(w, r.LabelsByArtistBand)
	p("   Top %d by artists connected (artists, albums, type, name, id):\n", TopLabelsByArtists)
	for i, l := range r.TopLabels {
		p("   %3d. %4d %5d  %-20s %s  %s\n", i+1, l.Artists, l.Albums, printable(typeName(l.Type)), printable(l.Name), printable(l.ID))
	}

	m := r.LabelsHere
	p("\n5. Our %d labels against the names found (case-folded, trimmed, exact)\n", len(m.Matches)+len(m.Unmatched))
	p("   Matched: %d\n", len(m.Matches))
	for _, match := range m.Matches {
		ids := make([]string, len(match.MusicBrainz))
		for i, l := range match.MusicBrainz {
			ids[i] = printable(l.ID)
		}
		p("     %d %q -> %s\n", match.Here.ID, match.Here.Name, strings.Join(ids, ", "))
	}
	p("   Ours with no match: %d\n", len(m.Unmatched))
	for _, h := range m.Unmatched {
		p("     %d %q\n", h.ID, h.Name)
	}
	p("   Labels found whose name none of ours has: %d\n", m.MusicBrainzLabelsUnmatched)

	p("\n6. Odd names\n")
	for _, g := range r.OddNames {
		p("   %s: %d\n", g.Rule, len(g.Labels))
		for i, l := range g.Labels {
			if i == OddNamePrintLimit {
				p("     ... %d more in the JSON\n", len(g.Labels)-OddNamePrintLimit)
				break
			}
			p("     %q (%s; %d artists, %d albums)\n", l.Name, printable(l.ID), l.Artists, l.Albums)
		}
	}

	p("\n7. Albums whose pressings disagree on the label: %d\n", r.PressingsDisagree.Albums)
	p("   Of those, with one label on more than half of the labelled pressings: %d\n", r.PressingsDisagree.WithOneLabelOnMajority)

	p("\n8. Pressings by status\n")
	printCounts(w, r.PressingsByStatus)
	p("   Albums that would lose every label if only %s pressings counted: %d\n", OfficialStatus, r.AlbumsLosingLabelsIfOfficialOnly)

	p("\n9. Albums whose MusicBrainz credit names more than one artist: %d\n", r.AlbumsWithJointCredits)
}

func printCounts(w io.Writer, counts []NamedCount) {
	for _, c := range counts {
		_, _ = fmt.Fprintf(w, "   %-28s %d\n", printable(c.Name)+":", c.Count)
	}
}
