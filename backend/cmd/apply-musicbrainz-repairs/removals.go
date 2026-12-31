package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// removals is a list of what a person reviewed and wants gone, for what no stored
// data proves to be another act's.
type removals struct {
	Players  []valueRemoval   `json:"players"`
	Photos   []valueRemoval   `json:"photos"`
	Releases []releaseRemoval `json:"releases"`

	digest string
}

// valueRemoval empties the album player or the photo of an artist, with the
// columns that say where it came from.
type valueRemoval struct {
	ArtistID uint   `json:"id"`
	Name     string `json:"name"`
	// Now is the address that was reviewed.
	Now string `json:"now"`
}

// releaseRemoval deletes a release that is credited to this artist alone.
type releaseRemoval struct {
	ID       uint   `json:"id"`
	Title    string `json:"title"`
	ArtistID uint   `json:"artist_id"`
	// Reviewed lifts what the import of the release by an admin left, and nothing
	// that anybody did with it later.
	Reviewed bool `json:"reviewed"`
}

func readRemovals(path string) (removals, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return removals{}, err
	}
	var in removals
	if err := mbtool.DecodeStrict(bytes.NewReader(raw), &in); err != nil {
		return removals{}, fmt.Errorf("%s is not a list of removals: %w", path, err)
	}
	if err := in.check(); err != nil {
		return removals{}, fmt.Errorf("%s: %w", path, err)
	}
	sum := sha256.Sum256(raw)
	in.digest = hex.EncodeToString(sum[:8])
	return in, nil
}

func (in removals) check() error {
	if len(in.Players)+len(in.Photos)+len(in.Releases) == 0 {
		return errors.New("it lists nothing")
	}
	for what, list := range map[string][]valueRemoval{"players": in.Players, "photos": in.Photos} {
		seen := map[uint]bool{}
		for _, v := range list {
			if v.ArtistID == 0 || seen[v.ArtistID] || strings.TrimSpace(v.Name) == "" || strings.TrimSpace(v.Now) == "" {
				return fmt.Errorf(`%s, artist %d: it is there twice, or lacks "id", "name" or "now"`, what, v.ArtistID)
			}
			seen[v.ArtistID] = true
		}
	}
	seen := map[uint]bool{}
	for _, r := range in.Releases {
		if r.ID == 0 || seen[r.ID] || strings.TrimSpace(r.Title) == "" || r.ArtistID == 0 {
			return fmt.Errorf(`release %d: it is there twice, or lacks "id", "title" or "artist_id"`, r.ID)
		}
		seen[r.ID] = true
	}
	return nil
}

func (in removals) artistIDs() []uint {
	var ids []uint
	for _, v := range slices.Concat(in.Players, in.Photos) {
		ids = append(ids, v.ArtistID)
	}
	for _, r := range in.Releases {
		ids = append(ids, r.ArtistID)
	}
	return ids
}

func (in removals) releaseIDs() []uint {
	var ids []uint
	for _, r := range in.Releases {
		ids = append(ids, r.ID)
	}
	return ids
}

func openRemovals(opts options, _ string) (mbtool.ApplyRun[change, plan], error) {
	in, err := readRemovals(opts.removalsPath)
	if err != nil {
		return mbtool.ApplyRun[change, plan]{}, err
	}
	var now stored
	return mbtool.ApplyRun[change, plan]{
		Title: "Removal of what a person reviewed",
		Intro: fmt.Sprintf("List: %s, digest %s, %d album players, %d photos, %d releases\n", opts.removalsPath, in.digest, len(in.Players), len(in.Photos), len(in.Releases)),
		Lock:  func(tx *gorm.DB) error { return lockStored(tx, nil, in.releaseIDs()) },
		Make: func(tx *gorm.DB) (p plan, err error) {
			if now, err = loadForRemovals(tx, in); err != nil {
				return plan{}, err
			}
			p = planRemovals(in, now)
			// Only the plan says which releases go.
			if now.nextPlayers, err = catalog.BandcampEmbedsWithoutReleases(tx, in.artistIDs(), p.releaseIDs()); err != nil {
				return plan{}, err
			}
			p.replaceLostPlayers(now)
			return p, nil
		},
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p)
			if err := printAfterRemovals(out, tx, p, now); err != nil {
				return err
			}
			return printEffects(out, tx, p)
		},
	}, nil
}

func loadForRemovals(tx *gorm.DB, in removals) (s stored, err error) {
	if err := refuseUnknownReleaseTables(tx); err != nil {
		return stored{}, err
	}
	if s.artists, err = loadArtists(tx); err != nil {
		return stored{}, err
	}
	if s.releases, err = loadReleases(tx, in.releaseIDs()); err != nil {
		return stored{}, err
	}
	s.releaseLinks, err = loadReleaseLinks(tx, in.artistIDs())
	return s, err
}

// planRemovals plans one change for each artist of the list that still has
// something of it as it was reviewed.
func planRemovals(in removals, now stored) plan {
	p := plan{Kind: mbtool.KindRemoval, Source: in.digest}
	leave := func(id uint, name, what, reason, detail string) {
		p.Skips = append(p.Skips, skip{ArtistID: id, Name: name, What: what, Reason: reason, Detail: detail})
	}
	// of gives the change of an artist, the same one for all its entries.
	of := func(artist *storedArtist) *change {
		i := slices.IndexFunc(p.Changes, func(c change) bool { return c.ArtistID == artist.ID })
		if i < 0 {
			i = len(p.Changes)
			p.Changes = append(p.Changes, change{ArtistID: artist.ID, Name: artist.Name, Before: values{}, After: values{}})
		}
		return &p.Changes[i]
	}
	for _, list := range []struct {
		field   string
		entries []valueRemoval
	}{{playerField, in.Players}, {photoField, in.Photos}} {
		address := columnsOf(list.field)[0]
		for _, v := range list.entries {
			artist := now.byID[v.ArtistID]
			switch {
			case artist == nil:
				leave(v.ArtistID, v.Name, list.field, skipGone, "")
			case artist.Name != v.Name:
				leave(v.ArtistID, v.Name, list.field, skipRenamed, show(&artist.Name))
			case trimmed(artist.all[address]) == "":
				leave(v.ArtistID, v.Name, list.field, skipDone, "")
			case *artist.all[address] != v.Now:
				leave(v.ArtistID, v.Name, list.field, skipNotJudged, show(artist.all[address]))
			default:
				empty := values{}
				for _, column := range columnsOf(list.field) {
					empty[column] = nil
				}
				of(artist).set(artist.columns(list.field), empty)
			}
		}
	}
	for _, v := range in.Releases {
		name, what := "", fmt.Sprintf("release %d", v.ID)
		artist, r := now.byID[v.ArtistID], now.releases[v.ID]
		if artist != nil {
			name = artist.Name
		}
		if r == nil {
			leave(v.ArtistID, name, what, skipDoneGone, "")
			continue
		}
		var holding, lifted []trace
		for _, t := range r.traces {
			if v.Reviewed && slices.Contains(liftable, t.kind) {
				lifted = append(lifted, t)
			} else {
				holding = append(holding, t)
			}
		}
		switch {
		case r.Title != v.Title:
			leave(v.ArtistID, name, what, skipRetitled, show(&r.Title))
		case artist == nil || len(r.credited) != 1 || r.credited[0] != v.ArtistID:
			leave(v.ArtistID, name, what, skipCredits, fmt.Sprintf("%q, artists %d", r.Title, r.credited))
		case len(holding) > 0:
			leave(v.ArtistID, name, what, skipTouched, fmt.Sprintf("%q: %s", r.Title, textOf(holding)))
		default:
			copied := r.releaseCopy
			for _, t := range lifted {
				copied.Lifted = append(copied.Lifted, t.text)
			}
			c := of(artist)
			c.Releases = append(c.Releases, copied)
		}
	}
	return p
}

func textOf(traces []trace) string {
	var texts []string
	for _, t := range traces {
		texts = append(texts, t.text)
	}
	return strings.Join(texts, ", ")
}

// replaceLostPlayers gives an artist whose album player came from a deleted
// release, and from none that stays, the next one by the catalog's rule or none,
// as the API does when it deletes a release.
func (p plan) replaceLostPlayers(now stored) {
	for i := range p.Changes {
		c := &p.Changes[i]
		player := now.byID[c.ArtistID].columns(playerField)
		if slices.Contains(c.fields(), playerField) || trimmed(player["bandcamp_embed_source"]) != catalogm.BandcampEmbedSourceReleaseDerived {
			continue
		}
		goes, stays := false, false
		for release, links := range now.releaseLinks[c.ArtistID] {
			if slices.Contains(links, trimmed(player["bandcamp_embed_url"])) {
				listed := slices.Contains(c.releaseIDs(), release)
				goes, stays = goes || listed, stays || !listed
			}
		}
		if !goes || stays {
			continue
		}
		next := values{"bandcamp_embed_url": nil, "bandcamp_embed_source": nil}
		if url, ok := now.nextPlayers[c.ArtistID]; ok {
			next = values{"bandcamp_embed_url": &url, "bandcamp_embed_source": player["bandcamp_embed_source"]}
		}
		c.set(player, next)
	}
}

// printAfterRemovals says what goes with the releases, and what can bring back
// what the plan empties: no column says that a player or a photo was refused.
func printAfterRemovals(out *bytes.Buffer, tx *gorm.DB, p plan, now stored) error {
	var players, photos, releases []change
	for _, c := range p.Changes {
		if url, written := c.After["bandcamp_embed_url"]; written && url == nil {
			players = append(players, c)
		}
		if slices.Contains(c.fields(), photoField) {
			photos = append(photos, c)
		}
		if len(c.Releases) > 0 {
			releases = append(releases, c)
		}
	}
	for _, part := range []struct {
		changes []change
		print   func(*bytes.Buffer, *gorm.DB, []change, stored) error
	}{{releases, printWhatGoesAlong}, {players, printNextPlayers}, {photos, printNextPhotos}} {
		if len(part.changes) == 0 {
			continue
		}
		if err := part.print(out, tx, part.changes, now); err != nil {
			return err
		}
	}
	return nil
}

func printWhatGoesAlong(out *bytes.Buffer, tx *gorm.DB, changes []change, _ stored) error {
	fmt.Fprintln(out, "What goes with the releases, and comes back with an undo:")
	for _, c := range changes {
		for _, r := range c.Releases {
			ids := r.names()
			fmt.Fprintf(out, "    release %d %q, links %q", r.ID, r.Title, r.addresses())
			for _, table := range []string{"labels", "tags"} {
				var names []string
				if err := tx.Raw(`SELECT name FROM `+table+` WHERE id IN ? ORDER BY name`, ids[table]).Scan(&names).Error; err != nil {
					return fmt.Errorf("reading the names of the %s: %w", table, err)
				}
				fmt.Fprintf(out, ", %s %q", table, names)
			}
			fmt.Fprintln(out)
		}
	}
	fmt.Fprintln(out)
	return nil
}

// printNextPlayers lists the releases that a new player can come from. One that
// does not belong to the artist gave the wrong player, and will again.
func printNextPlayers(out *bytes.Buffer, tx *gorm.DB, changes []change, now stored) error {
	fmt.Fprint(out, `What can put in an album player again, since no column says that one was refused:
  The catalog fills an empty player from the artist's releases, by the rule named below, once a release of
    the artist is added or gets a listening link; and backfill-artist-bandcamp-embeds, which a person runs,
    does so at once. A wrong release keeps giving a wrong player until it, or its link, is gone.
  Saving or accepting the artist's Bandcamp page anew asks that page for an album.
`)
	for _, c := range changes {
		artist, gone := now.byID[c.ArtistID], c.releaseIDs()
		next, any := now.nextPlayers[c.ArtistID]
		rule := "nothing now"
		if any {
			rule = show(&next)
		}
		fmt.Fprintf(out, "    artist %d %q, Bandcamp page %s: the rule gives %s\n", c.ArtistID, c.Name, show(artist.all["bandcamp"]), rule)
		var rows []struct {
			ID         uint
			Title, URL string
			Source     string
			Year       *int
			Known      bool
		}
		if err := tx.Raw(`SELECT DISTINCT r.id, r.title, btrim(l.url) AS url, coalesce(l.source, 'unknown') AS source, r.release_year AS year,
				r.musicbrainz_release_group_id IS NOT NULL AS known
			FROM artist_releases ar JOIN releases r ON r.id = ar.release_id JOIN release_external_links l ON l.release_id = r.id
			WHERE ar.artist_id = ? ORDER BY r.id, 3, 4`, c.ArtistID).Scan(&rows).Error; err != nil {
			return fmt.Errorf("reading the artist's releases: %w", err)
		}
		found := false
		for _, r := range rows {
			if slices.Contains(gone, r.ID) || !utils.IsValidBandcampEmbedURL(r.URL) {
				continue
			}
			year := "no year"
			if r.Year != nil {
				year = fmt.Sprint(*r.Year)
			}
			fmt.Fprintf(out, "        release %d %q, %s, %q, link from %q", r.ID, r.Title, year, r.URL, r.Source)
			if !r.Known {
				fmt.Fprint(out, ", without a MusicBrainz id")
			}
			if r.URL == trimmed(c.Before["bandcamp_embed_url"]) {
				fmt.Fprint(out, ", GAVE THE PLAYER THAT GOES")
				found = true
			}
			fmt.Fprintln(out)
		}
		if !found {
			fmt.Fprintf(out, "        no release that stays has the player that goes; it is stored as %s\n", show(c.Before["bandcamp_embed_source"]))
		}
	}
	fmt.Fprintln(out)
	return nil
}

func printNextPhotos(out *bytes.Buffer, tx *gorm.DB, changes []change, now stored) error {
	fmt.Fprint(out, `What can put in the same photo again, since no column says that one was refused:
  ENABLE_IMAGE_ENRICH_SWEEP=1 on the server, and backfill-commons-photos, which a person runs, look an artist
    without a photo up by NAME. Where MusicBrainz has one act of that name, its photo is taken unless our
    artist has another Spotify, Bandcamp or SoundCloud link than that act. Of several, only a link that both
    have picks one.
  The sweep passes over an artist that it looked up in the last 90 days (IMAGE_ENRICH_SWEEP_REATTEMPT_DAYS).
    Nothing holds it, or the command, back for good. This run does not touch that date.
`)
	for _, c := range changes {
		var looked string
		if err := tx.Raw(`SELECT coalesce(to_char(image_enrich_attempted_at AT TIME ZONE 'UTC', 'YYYY-MM-DD'), 'never') FROM artists WHERE id = ?`, c.ArtistID).Scan(&looked).Error; err != nil {
			return fmt.Errorf("reading when the photo was looked for: %w", err)
		}
		var links []string
		for _, field := range []string{"spotify", "bandcamp", "soundcloud"} {
			if link := now.byID[c.ArtistID].all[field]; trimmed(link) != "" {
				links = append(links, *link)
			}
		}
		fmt.Fprintf(out, "    artist %d %q: last looked up by the sweep %s, links that can keep it out %q\n", c.ArtistID, c.Name, looked, links)
	}
	fmt.Fprintln(out)
	return nil
}
