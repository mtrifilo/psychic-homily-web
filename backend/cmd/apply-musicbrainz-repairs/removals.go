package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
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
	// Reviewed lifts the import's entry in the admin log, the tags and votes of the
	// admin who imported it, and every label, whoever set it.
	Reviewed bool `json:"reviewed"`
}

func readRemovals(path string) (in removals, err error) {
	if in.digest, err = mbtool.ReadReviewed(path, "list of removals", &in); err != nil {
		return removals{}, err
	}
	if err := in.check(); err != nil {
		return removals{}, fmt.Errorf("%s: %w", path, err)
	}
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
			return p, p.replaceLostPlayers(tx, now)
		},
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p)
			if err := printAfterRemovals(out, tx, p, now.artists); err != nil {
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
	if s.artists, err = loadArtistsWhere(tx, `id IN ?`, in.artistIDs()); err != nil {
		return stored{}, err
	}
	s.releases, err = loadReleases(tx, in.releaseIDs())
	return s, err
}

// planRemovals plans one change for each artist of the list that still has
// something of it as it was reviewed.
func planRemovals(in removals, now stored) plan {
	p := plan{Kind: mbtool.KindRemoval, Source: in.digest}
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
			leave := func(reason, detail string) {
				p.Skips = append(p.Skips, skip{ArtistID: v.ArtistID, Name: v.Name, What: list.field, Reason: reason, Detail: detail})
			}
			artist := now.byID[v.ArtistID]
			switch {
			case artist == nil:
				leave(skipGone, "")
			case artist.Name != v.Name:
				leave(skipRenamed, show(&artist.Name))
			case trimmed(artist.all[address]) == "":
				leave(skipDone, "")
			case *artist.all[address] != v.Now:
				leave(skipNotJudged, show(artist.all[address]))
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
		s := skip{ArtistID: v.ArtistID, What: fmt.Sprintf("release %d", v.ID)}
		artist, r := now.byID[v.ArtistID], now.releases[v.ID]
		if artist != nil {
			s.Name = artist.Name
		}
		var lifted []trace
		switch {
		case r == nil:
			s.Reason = skipDoneGone
		case r.Title != v.Title:
			s.Reason, s.Detail = skipRetitled, show(&r.Title)
		default:
			lifted, s.Reason, s.Detail = r.whyStays(v.ArtistID, v.Reviewed)
		}
		if s.Reason != "" {
			p.Skips = append(p.Skips, s)
			continue
		}
		copied := r.releaseCopy
		copied.Lifted = lifted
		// It is credited to the artist, so the artist is there.
		c := of(artist)
		c.Releases = append(c.Releases, copied)
	}
	return p
}

// replaceLostPlayers gives an artist whose album player came from a deleted
// release, and from none that stays, the next one by the catalog's rule or none,
// as the API does when it deletes a release.
func (p plan) replaceLostPlayers(tx *gorm.DB, now stored) error {
	var owners []uint
	for _, c := range p.Changes {
		if len(c.Releases) > 0 {
			owners = append(owners, c.ArtistID)
		}
	}
	if len(owners) == 0 {
		return nil
	}
	releaseLinks, err := loadReleaseLinks(tx, owners)
	if err != nil {
		return err
	}
	nextPlayers, err := catalog.BandcampEmbedsWithoutReleases(tx, owners, p.releaseIDs())
	if err != nil {
		return err
	}
	for i := range p.Changes {
		c := &p.Changes[i]
		player := now.byID[c.ArtistID].columns(playerField)
		if slices.Contains(c.fields(), playerField) || trimmed(player["bandcamp_embed_source"]) != catalogm.BandcampEmbedSourceReleaseDerived {
			continue
		}
		goes, stays := false, false
		for release, links := range releaseLinks[c.ArtistID] {
			if slices.Contains(links, trimmed(player["bandcamp_embed_url"])) {
				listed := slices.Contains(c.releaseIDs(), release)
				goes, stays = goes || listed, stays || !listed
			}
		}
		if !goes || stays {
			continue
		}
		url, ok := nextPlayers[c.ArtistID]
		c.set(player, derivedPlayer(url, ok))
	}
	return nil
}

// printAfterRemovals says what goes with the releases, and what can bring back
// what the plan empties: no column says that a player or a photo was refused.
func printAfterRemovals(out *bytes.Buffer, tx *gorm.DB, p plan, now artists) error {
	var players, photos, releases []change
	for _, c := range p.Changes {
		if slices.Contains(c.fields(), playerField) {
			players = append(players, c)
		}
		if slices.Contains(c.fields(), photoField) {
			photos = append(photos, c)
		}
		if len(c.Releases) > 0 {
			releases = append(releases, c)
		}
	}
	if err := printWhatGoesAlong(out, tx, releases, now); err != nil {
		return err
	}
	if err := printNextPlayers(out, tx, players, p.releaseIDs(), now); err != nil {
		return err
	}
	return printNextPhotos(out, tx, photos, now)
}

func printWhatGoesAlong(out *bytes.Buffer, tx *gorm.DB, changes []change, now artists) error {
	if len(changes) == 0 {
		return nil
	}
	fmt.Fprintln(out, "What goes with the releases, and comes back with an undo:")
	again := []string{}
	for _, c := range changes {
		artist := now.byID[c.ArtistID]
		for _, r := range c.Releases {
			var of struct {
				Group *string `json:"musicbrainz_release_group_id"`
			}
			if err := json.Unmarshal(r.Rows["releases"][0], &of); err != nil {
				return err
			}
			if artist.mbid() != "" {
				line := fmt.Sprintf("release %d, artist last read %s", r.ID, cmp.Or(shared.DerefOrEmpty(artist.all["discography_synced_at"]), "never"))
				if trimmed(of.Group) == "" {
					line += ", only if MusicBrainz has an album of this title: the release has no MusicBrainz id"
				}
				again = append(again, line)
			}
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
	fmt.Fprintf(out, `What can create a deleted release again, as a new one, after which the undo leaves the old one out:
  an admin's import of the page it came from, for any release;
  ENABLE_ARTIST_DISCOGRAPHY_SWEEP=1, 90 days after it last read the artist, and backfill-artist-discography,
    which a person runs, for an album or EP of an artist that keeps its MusicBrainz id: %d
`, len(again))
	for _, line := range again {
		fmt.Fprintf(out, "    %s\n", line)
	}
	fmt.Fprintln(out)
	return nil
}

// printNextPlayers lists the releases that a new player can come from. One that
// does not belong to the artist gave the wrong player, and will again.
func printNextPlayers(out *bytes.Buffer, tx *gorm.DB, changes []change, gone []uint, now artists) error {
	if len(changes) == 0 {
		return nil
	}
	var ids []uint
	for _, c := range changes {
		ids = append(ids, c.ArtistID)
	}
	nextPlayers, err := catalog.BandcampEmbedsWithoutReleases(tx, ids, gone)
	if err != nil {
		return err
	}
	fmt.Fprint(out, `What can put in an album player again, since no column says that one was refused:
  The catalog fills an empty player from the artist's releases once one is added or gets a listening link,
    and backfill-artist-bandcamp-embeds, which a person runs, does so at once. Its rule takes the latest year,
    then an album before a track, then the lowest id; a release without a year comes last. A wrong release
    can give a wrong player until it is gone.
  ENABLE_RELEASE_LINKS_SWEEP=1, and backfill-release-links, which a person runs, give a release that has a
    MusicBrainz id and no Bandcamp link one, also where a person took it away.
  Saving or accepting the artist's Bandcamp page anew asks that page for an album. An artist with a
    MusicBrainz id and without a page can get one from ENABLE_ARTIST_LINKS_SWEEP=1.
`)
	for _, c := range changes {
		artist, rule := now.byID[c.ArtistID], "nothing now"
		if next, ok := nextPlayers[c.ArtistID]; ok {
			rule = show(&next)
		}
		fmt.Fprintf(out, "    artist %d %q, Bandcamp page %s: the player that goes is stored as %s, the rule gives %s\n",
			c.ArtistID, c.Name, show(artist.all["bandcamp"]), show(c.Before["bandcamp_embed_source"]), rule)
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
				found = true
				// The same album can have come from the artist's page or from a person.
				if trimmed(c.Before["bandcamp_embed_source"]) == catalogm.BandcampEmbedSourceReleaseDerived {
					fmt.Fprint(out, ", GAVE THE PLAYER THAT GOES")
				} else {
					fmt.Fprint(out, ", has the address of the player that goes")
				}
			}
			fmt.Fprintln(out)
		}
		if !found {
			fmt.Fprintln(out, "        no release that stays has the player that goes")
		}
		var linkless int64
		if err := tx.Raw(`SELECT count(*) FROM releases r WHERE id IN (SELECT release_id FROM artist_releases WHERE artist_id = ?) AND id NOT IN ?
				AND btrim(coalesce(musicbrainz_release_group_id, '')) <> ''
				AND NOT EXISTS (SELECT 1 FROM release_external_links l WHERE l.release_id = r.id AND lower(l.platform) = 'bandcamp')`,
			c.ArtistID, append([]uint{0}, gone...)).Scan(&linkless).Error; err != nil {
			return fmt.Errorf("counting the releases without a link: %w", err)
		}
		fmt.Fprintf(out, "        releases that can still get a Bandcamp link from MusicBrainz: %d\n", linkless)
	}
	fmt.Fprintln(out)
	return nil
}

func printNextPhotos(out *bytes.Buffer, tx *gorm.DB, changes []change, now artists) error {
	if len(changes) == 0 {
		return nil
	}
	fmt.Fprint(out, `What can put in the same photo again, since no column says that one was refused:
  ENABLE_IMAGE_ENRICH_SWEEP=1 on the server, and backfill-commons-photos, which a person runs, look an artist
    without a photo up by NAME. Where MusicBrainz has one act of that name, its photo is taken unless our
    artist has another Spotify, Bandcamp or SoundCloud link than that act. Of several, only a link that both
    have picks one.
  backfill-spotify-images, which a person runs, takes the photo of the artist's own Spotify link.
  The sweep passes over an artist that it looked up in the last 90 days (IMAGE_ENRICH_SWEEP_REATTEMPT_DAYS).
    Nothing holds it, or the commands, back for good. This run does not touch that date.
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
		fmt.Fprintf(out, "    artist %d %q: last looked up by the sweep %s, links that can keep out the photo of a namesake %q\n", c.ArtistID, c.Name, looked, links)
	}
	fmt.Fprintln(out)
	return nil
}
