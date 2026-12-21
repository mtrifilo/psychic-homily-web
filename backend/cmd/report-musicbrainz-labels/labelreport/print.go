package labelreport

import (
	"fmt"
	"io"
	"strings"
)

// Print writes the report for a person to read. The JSON holds everything
// Print leaves out.
func Print(w io.Writer, r Report) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	run := r.Run

	p("=== MusicBrainz album labels: report (nothing written to the database) ===\n")
	p("Database:        %s\nMusicBrainz API: %s\n", run.Database, run.MusicBrainzAPI)
	if r.Partial {
		p("\nPARTIAL REPORT: it covers %d of %d artists with a MusicBrainz id, and only their albums.\n", len(run.CoveredArtistIDs), run.ArtistsWithMBID)
	} else {
		p("\nCovers all %d artists with a MusicBrainz id and their albums.\n", run.ArtistsWithMBID)
	}
	if n := len(run.CoveredArtistIDs); n > 0 {
		p("Artists covered, walked by id: %d (first id %d, last id %d): browsed %d, browse failed %d, invalid id %d\n",
			n, run.CoveredArtistIDs[0], run.CoveredArtistIDs[n-1], run.ArtistsDone, len(run.ArtistsFailed), len(run.ArtistsBadMBID))
		if len(run.ArtistsFailed)+len(run.ArtistsBadMBID) > 0 {
			p("The albums of an artist whose browse failed or whose id is invalid were each browsed by release group.\n")
		}
	}
	if run.Stopped {
		p("STOPPED: %s\n", run.StopReason)
	}
	if run.AlbumsWithoutBrowsableArtist > 0 {
		p("Albums with a release group id but no credited artist with a MusicBrainz id (no run covers them): %d\n", run.AlbumsWithoutBrowsableArtist)
	}

	p("\n1. Requests\n")
	p("   HTTP requests sent:          %d (%.0f s)\n", run.HTTPRequests, run.DurationSeconds)
	p("   Pages fetched:               %d\n", run.PagesFetched)
	p("   Pages served from cache:     %d\n", run.PagesFromCache)
	p("   Declined by MusicBrainz:     %d\n", run.Declines)
	p("   Sent again after a decline:  %d\n", run.Retries)
	p("   Artists done:                %d (truncated at the page bound: %d)\n", run.ArtistsDone, len(run.ArtistsTruncated))
	p("   Artist browses failed:       %d\n", len(run.ArtistsFailed))
	p("   Artists with an invalid id:  %d\n", len(run.ArtistsBadMBID))
	p("   Artists remaining:           %d\n", run.ArtistsRemaining)
	p("   Album browses needed:        %d (done %d, failed %d)\n", run.AlbumBrowsesNeeded, run.AlbumBrowsesDone, run.AlbumBrowsesFailed)

	a := r.Albums
	p("\n2. Albums of ours covered: %d\n", a.Covered)
	p("   With at least one label:     %d\n", a.WithLabel)
	p("   Found, with no label:        %d\n", a.WithoutLabel)
	p("   Not found at MusicBrainz:    %d\n", a.NotFound)
	p("   Lookup failed:               %d\n", a.Failed)
	p("   Not looked up:               %d\n", a.NotLookedUp)
	p("   Found by an artist browse:   %d; by an album browse: %d\n", a.FoundByArtistBrowse, a.FoundByAlbumBrowse)
	p("   Already carrying a label here: %d\n", a.AlreadyLabelledHere)

	p("\n3. Distinct MusicBrainz labels found: %d\n", r.DistinctLabels)
	printCounts(w, r.LabelsByType)

	p("\n4. Labels by how many of our artists they connect\n")
	printCounts(w, r.LabelsByArtistBand)
	p("   Top %d by artists connected (artists, albums, type, name, id):\n", TopLabelsByArtists)
	for i, l := range r.TopLabels {
		p("   %3d. %4d %5d  %-20s %s  %s\n", i+1, l.Artists, l.Albums, typeName(l.Type), l.Name, l.ID)
	}

	m := r.LabelsHere
	p("\n5. Our %d labels against the names found (case-folded, trimmed, exact)\n", len(m.Matches)+len(m.Unmatched))
	p("   Matched: %d\n", len(m.Matches))
	for _, match := range m.Matches {
		ids := make([]string, len(match.MusicBrainz))
		for i, l := range match.MusicBrainz {
			ids[i] = l.ID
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
			p("     %q (%s; %d artists, %d albums)\n", l.Name, l.ID, l.Artists, l.Albums)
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
		_, _ = fmt.Fprintf(w, "   %-28s %d\n", c.Name+":", c.Count)
	}
}
