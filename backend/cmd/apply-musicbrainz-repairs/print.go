package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

// printPlan lists the plan by artist and what it leaves out by reason. Values and
// names are quoted, which also escapes characters that could rewrite or reorder
// the line.
func printPlan(out *bytes.Buffer, p plan) {
	verb, what := "repair", "delete"
	switch p.Kind {
	case mbtool.KindRemoval:
		verb = "change"
	case mbtool.KindUndo:
		verb, what = "put back", "put back"
	}
	perField, plays, members := map[string]int{}, 0, 0
	for _, c := range p.Changes {
		for _, field := range c.fields() {
			perField[field]++
		}
		for _, r := range c.Releases {
			plays += len(r.Plays)
		}
		members += len(c.Members)
	}
	fmt.Fprintf(out, "To %s: %d artists\n", verb, len(p.Changes))
	for _, field := range allFields {
		if perField[field] > 0 {
			fmt.Fprintf(out, "  %-26s %6d\n", field, perField[field])
		}
	}
	fmt.Fprintf(out, "  %-26s %6d, linked to %d radio plays\n", "releases to "+what, len(p.releaseIDs()), plays)
	if members > 0 {
		fmt.Fprintf(out, "  %-26s %6d\n", "computed links to "+what, members)
	}
	for _, c := range p.Changes {
		fmt.Fprintf(out, "\n  artist %d %q\n", c.ArtistID, c.Name)
		for _, field := range c.fields() {
			fmt.Fprintf(out, "    %s: %s -> %s\n", field, c.Before.of(field), c.After.of(field))
		}
		for _, m := range c.Members {
			fmt.Fprintf(out, "    %s the link %q of %d and %d\n", what, m.Type, m.Source, m.Target)
		}
		for _, r := range c.Releases {
			fmt.Fprintf(out, "    %s release %d %q", what, r.ID, r.Title)
			if len(r.Plays) > 0 {
				fmt.Fprintf(out, ", %d plays", len(r.Plays))
			}
			if p.Kind == mbtool.KindUndo {
				// What visitors can open again.
				fmt.Fprintf(out, ", links %q, labels %d, tags %d, votes %d", r.addresses(), len(r.Rows["release_labels"]), len(r.Rows[tagTable]), len(r.Rows[voteTable]))
			}
			if len(r.Lifted) > 0 {
				fmt.Fprintf(out, "; reviewed, though %s", textOf(r.Lifted))
			}
			fmt.Fprintln(out)
		}
	}
	if p.Kind == mbtool.KindRepair {
		fmt.Fprintf(out, "\nTo delete, and yet on the Bandcamp page that the artist keeps; look at them before --confirm: %d\n", len(p.Doubtful))
		for _, line := range p.Doubtful {
			fmt.Fprintf(out, "    %s\n", line)
		}
	}
	fmt.Fprintf(out, "\nLeft out now: %d\n", len(p.Skips))
	for _, reason := range skipReasons {
		var lines []string
		for _, s := range p.Skips {
			if s.Reason != reason {
				continue
			}
			line := fmt.Sprintf("    artist %d %q, %s", s.ArtistID, s.Name, s.What)
			if s.Detail != "" {
				line += fmt.Sprintf(" (%s)", s.Detail)
			}
			lines = append(lines, line+"\n")
		}
		if len(lines) > 0 {
			fmt.Fprintf(out, "  %s: %d\n%s", reason, len(lines), strings.Join(lines, ""))
		}
	}
	fmt.Fprintln(out)
}

// printDerived lists by artist what jobs made from a match and this run leaves.
func printDerived(out *bytes.Buffer, tx *gorm.DB, entries []entry, p plan, now stored) error {
	changes := map[uint]change{}
	for _, c := range p.Changes {
		changes[c.ArtistID] = c
	}
	judged := map[uint]entry{}
	for _, e := range entries {
		if reason, _ := now.whyNotJudged(e); reason == "" {
			judged[e.ArtistID] = e
		}
	}
	artistIDs, _ := idsOf(entries)
	var rows []struct {
		ID                                              uint
		Photo                                           *string
		LastAnswers, Suggestions, Labels, Tags, Aliases int
		Plays                                           int
		Wrong                                           string
	}
	wrongIDs, err := json.Marshal(judged)
	if err != nil {
		return err
	}
	if err := tx.Raw(`
SELECT a.id, CASE WHEN coalesce(btrim(a.image_url), '') <> '' THEN coalesce(a.image_source, 'unknown') END AS photo,
	(SELECT count(*) FROM musicbrainz_artist_rels_last_answers x WHERE x.artist_id = a.id) AS last_answers,
	(SELECT count(*) FROM artist_link_suggestions x WHERE x.artist_id = a.id AND x.status = 'pending' AND lower(btrim(x.mb_artist_id)) IS DISTINCT FROM w.mbid) AS suggestions,
	(SELECT coalesce(string_agg(x.url, ' ' ORDER BY x.id), '') FROM artist_link_suggestions x WHERE x.artist_id = a.id AND x.status = 'pending' AND lower(btrim(x.mb_artist_id)) = w.mbid) AS wrong,
	(SELECT count(*) FROM artist_labels x WHERE x.artist_id = a.id) AS labels,
	(SELECT count(*) FROM entity_tags x WHERE x.entity_type = 'artist' AND x.entity_id = a.id) AS tags,
	(SELECT count(*) FROM artist_aliases x WHERE x.artist_id = a.id) AS aliases,
	(SELECT count(*) FROM radio_plays x WHERE x.artist_id = a.id AND lower(btrim(x.musicbrainz_artist_id)) = w.mbid) AS plays
FROM artists a CROSS JOIN LATERAL (SELECT CAST(? AS jsonb) -> a.id::text ->> 'mbid' AS mbid) w WHERE a.id IN ? ORDER BY a.id`, string(wrongIDs), artistIDs).Scan(&rows).Error; err != nil {
		return fmt.Errorf("reading what jobs made: %w", err)
	}
	var proven, open, plays, waiting bytes.Buffer
	counts := map[string]int{}
	for _, r := range rows {
		e, ok := judged[r.ID]
		if !ok {
			continue
		}
		artist, c := now.byID[r.ID], changes[r.ID]
		say := func(to *bytes.Buffer, kind, format string, args ...any) {
			counts[kind]++
			fmt.Fprintf(to, "    artist %d %q: %s\n", r.ID, artist.Name, fmt.Sprintf(format, args...))
		}
		if player := artist.columns(playerField); player["bandcamp_embed_url"] != nil && !slices.Contains(c.fields(), playerField) {
			if why := now.wrongPlayer(e, c, artist); why != "" {
				say(&proven, clearPlayers, "album player %s, %s", player, why)
			} else {
				say(&open, "album player", "album player %s", player)
			}
		}
		if marks := artist.columns(marksField); !marks.same(noMarks) && !slices.Contains(c.fields(), marksField) {
			say(&proven, clearMarks, "import marks %s", marks)
		}
		if !slices.Contains(p.Clear, clearMembers) {
			for _, m := range now.members[r.ID] {
				say(&proven, clearMembers, "computed link %q of %d and %d", m.Type, m.Source, m.Target)
			}
		}
		if r.Photo != nil {
			say(&open, "photo", "photo, source %q", *r.Photo)
		}
		for _, k := range []struct {
			kind string
			n    int
		}{{"roster labels", r.Labels}, {"tags", r.Tags}, {"aliases", r.Aliases}, {"pending link suggestions", r.Suggestions}} {
			if k.n > 0 {
				say(&open, k.kind, "%s: %d", k.kind, k.n)
			}
		}
		if r.Wrong != "" {
			say(&waiting, "waiting", "%q", r.Wrong)
		}
		if r.Plays > 0 {
			say(&plays, "plays", "%d radio plays", r.Plays)
		}
		if r.LastAnswers > 0 {
			counts["last answers"]++
		}
	}
	fmt.Fprintf(out, "Made by jobs from the wrong match, and left unless --clear-derived names it: %s %d, %s %d, %s %d\n%s",
		clearPlayers, counts[clearPlayers], clearMarks, counts[clearMarks], clearMembers, counts[clearMembers], proven.String())
	fmt.Fprintf(out, "Left in the admin queue, and made from the wrong id: link suggestions of %d artists; reject them there, since accepting one brings the link back\n%s", counts["waiting"], waiting.String())
	fmt.Fprintf(out, "Left with the artist, though the station gave the wrong MusicBrainz id with them, so perhaps the other act's: plays of %d artists\n%s", counts["plays"], plays.String())
	fmt.Fprintf(out, "Left, and nothing stored proves where it came from: photos %d, album players %d, artists with roster labels %d, tags %d, aliases %d, pending link suggestions %d\n%s",
		counts["photo"], counts["album player"], counts["roster labels"], counts["tags"], counts["aliases"], counts["pending link suggestions"], open.String())
	fmt.Fprintf(out, "Left, and counts for nothing without the id: the last MusicBrainz answer about members, of %d artists\n\n", counts["last answers"])
	return nil
}

// recentDays is how far back an artist counts as recent for the scene email,
// which goes out weekly.
const recentDays = 7

// printEffects says what follows from the plan beyond the rows.
func printEffects(out *bytes.Buffer, tx *gorm.DB, p plan) error {
	if len(p.Changes) == 0 {
		return nil
	}
	var pages, places, otherPlaces, handLinked []uint
	noCity := 0
	var artistRoundup, labelRoundup struct{ all, unsent int }
	for _, c := range p.Changes {
		if len(c.After) > 0 {
			pages = append(pages, c.ArtistID)
		}
		if city, written := c.After["city"]; written && city != nil {
			places = append(places, c.ArtistID)
		} else if written {
			noCity++
		} else {
			otherPlaces = append(otherPlaces, c.ArtistID)
		}
		for _, r := range c.Releases {
			unknown := false
			for _, table := range []string{"artist_release_alert_batch", "label_release_alert_batch", "release_external_links", "release_label_assertions"} {
				for _, row := range r.Rows[table] {
					var of struct {
						Source     *string `json:"source"`
						Dispatched *string `json:"dispatched_at"`
					}
					if err := json.Unmarshal(row, &of); err != nil {
						return err
					}
					switch {
					case table == "artist_release_alert_batch":
						artistRoundup.all++
						if of.Dispatched == nil {
							artistRoundup.unsent++
						}
					case table == "label_release_alert_batch":
						labelRoundup.all++
						if of.Dispatched == nil {
							labelRoundup.unsent++
						}
					case of.Source == nil || *of.Source == catalogm.ConnectionFactSourceUnknown:
						unknown = true
					}
				}
			}
			if unknown {
				handLinked = append(handLinked, r.ID)
			}
		}
	}
	fmt.Fprintf(out, `What follows on the server:
  artist pages with a new date in the sitemap, sent to IndexNow where INDEXNOW_KEY is set: %d
  pages of the releases and of their artists are refreshed by triggers; the other artist pages show the
    change when their cached copy has expired, an hour at most.
`, len(pages))
	if p.Kind == mbtool.KindUndo {
		fmt.Fprintf(out, "  releases put back into the weekly release email: %d, not mailed yet: %d; the next one can name those\n", artistRoundup.all, artistRoundup.unsent)
		fmt.Fprintf(out, "  releases put back into the weekly label roundup: %d, not sent yet: %d; the next one can name those\n", labelRoundup.all, labelRoundup.unsent)
		fmt.Fprint(out, "  The releases have their old addresses again. Something a job made since stays.\n\n")
		return nil
	}
	fmt.Fprintf(out, "  releases that drop out of the weekly release email: %d, not mailed yet: %d\n", artistRoundup.all, artistRoundup.unsent)
	fmt.Fprintf(out, "  releases that drop out of the weekly label roundup: %d, not sent yet: %d\n", labelRoundup.all, labelRoundup.unsent)
	fmt.Fprintln(out, "  The old address of a deleted release answers 404, as after any deletion.")
	if len(handLinked) > 0 {
		fmt.Fprintf(out, "  Releases to delete with a listening link or a label of no known source, so perhaps from a person or\n    from the artist's own page; look at them before --confirm: %d\n", handLinked)
	}
	if p.Kind == mbtool.KindRemoval {
		fmt.Fprint(out, "  The admin log keeps its entries about a deleted release, and gets none about the deletion.\n\n")
		return nil
	}
	count := func(into *int64, query string, args ...any) error {
		if err := tx.Raw(query, args...).Scan(into).Error; err != nil {
			return fmt.Errorf("counting what follows: %w", err)
		}
		return nil
	}
	var recent, exposed, stayEmpty int64
	if len(places) > 0 {
		if err := count(&recent, `SELECT count(*) FROM artists WHERE id IN ? AND created_at > now() - make_interval(days => ?)`, places, recentDays); err != nil {
			return err
		}
	}
	if len(otherPlaces) > 0 {
		if err := count(&stayEmpty, `SELECT count(*) FROM artists WHERE id IN ? AND coalesce(btrim(city), '') = ''`, otherPlaces); err != nil {
			return err
		}
	}
	ids := make([]uint, len(p.Changes))
	for i, c := range p.Changes {
		ids[i] = c.ArtistID
	}
	if err := count(&exposed, `SELECT count(*) FROM artists WHERE id IN ? AND data_source IS DISTINCT FROM 'musicbrainz'`, ids); err != nil {
		return err
	}
	fmt.Fprintf(out, `  artists with a new place that were added in the last %d days, which the next weekly scene email can
    name as new bands: %d
What could bring the wrong match back by name:
  ENABLE_ARTIST_LOCATION_SWEEP=1, for the artists that end without a city: %d
  the enrichment of newly imported shows, for artists whose data source is not musicbrainz: %d
  backfill-artist-location, propose-musicbrainz-ids and sweep-link-suggestions, which a person runs.
data_source, source_confidence and last_verified_at stay as the wrong match wrote them. A data source of
  musicbrainz is what keeps the enrichment of newly imported shows from matching the artist by name again.

`, recentDays, recent, noCity+int(stayEmpty), exposed)
	return nil
}
