package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/pipeline"
)

// compilationType is what MusicBrainz calls a compilation.
const compilationType = "Compilation"

// decider compares our albums with the download and collects the report.
type decider struct {
	theirs   *mbdump.AlbumCredits
	excluded map[uint][]string
	// holders lists our artists by the current id they have, and namedOnly those
	// without an id, by nameKey.
	holders, namedOnly map[string][]*ourArtist

	found  []foundCredit
	joint  map[uint]*credits.JointEntry
	report *credits.Report
}

type foundCredit struct {
	credits.Credit
	rank int
}

// holding is why a credit is held back, in words.
type holding map[credits.Reason]string

// decideAll fills in the lists of r and the counts of what it passes over.
func decideAll(r *credits.Report, artists []*ourArtist, albums []*ourAlbum, theirs *mbdump.AlbumCredits, excluded map[uint][]string) {
	d := decider{theirs: theirs, excluded: excluded, holders: map[string][]*ourArtist{}, namedOnly: map[string][]*ourArtist{},
		joint: map[uint]*credits.JointEntry{}, report: r}
	r.Proposed, r.Held, r.NotInDownload, r.JointEntries = []credits.Credit{}, []credits.Credit{}, []credits.Album{}, []credits.JointEntry{}
	r.Counts.RolesDiffer = map[string]int{}
	gone := maps.Clone(excluded)
	for _, a := range artists {
		delete(gone, a.ArtistID)
		if a.MBID == "" {
			d.namedOnly[nameKey(a.Name)] = append(d.namedOnly[nameKey(a.Name)], a)
			continue
		}
		if theirs.Artists[a.MBID] == "" {
			r.Counts.ArtistIDsUnknown++
		}
		d.holders[d.current(a.MBID)] = append(d.holders[d.current(a.MBID)], a)
	}
	r.ExcludedGone = append([]uint{}, slices.Sorted(maps.Keys(gone))...)
	for _, album := range albums {
		d.decideAlbum(album)
	}
	slices.SortStableFunc(d.found, func(a, b foundCredit) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.Album.ReleaseID, b.Album.ReleaseID))
	})
	for _, c := range d.found {
		if len(c.Reasons) == 0 {
			r.Proposed = append(r.Proposed, c.Credit)
		} else {
			r.Held = append(r.Held, c.Credit)
		}
	}
	for _, entry := range d.joint {
		r.JointEntries = append(r.JointEntries, *entry)
	}
	slices.SortFunc(r.JointEntries, func(a, b credits.JointEntry) int { return cmp.Compare(a.ArtistID, b.ArtistID) })
}

// current is the id that replaced a merged one. One that the download lacks
// stays as it is, so that two artists of ours with it still share it.
func (d *decider) current(id string) string { return cmp.Or(d.theirs.Artists[id], id) }

// nameKey is the form in which two names count as one. A name without a Latin
// letter or a digit has no normalized form, so it is compared as it is.
func nameKey(name string) string {
	return cmp.Or(pipeline.NormalizeArtistName(name), strings.ToLower(strings.TrimSpace(name)))
}

// unsafe says why the MusicBrainz id of one of our artists proves nothing, by
// SharedID and Excluded. It is empty when nothing is known against it.
func (d *decider) unsafe(a *ourArtist) holding {
	held := holding{}
	if a.MBID != "" {
		if holders := d.holders[d.current(a.MBID)]; len(holders) > 1 {
			held[credits.SharedID] = fmt.Sprintf("the id of artist %d, %s, is also on %s", a.ArtistID, a.Name, describe(holders, a))
		}
	}
	if reasons, ok := d.excluded[a.ArtistID]; ok {
		held[credits.Excluded] = fmt.Sprintf("artist %d, %s, is excluded: %s", a.ArtistID, a.Name, strings.Join(reasons, "; "))
	}
	return held
}

func describe(artists []*ourArtist, but *ourArtist) string {
	var out []string
	for _, a := range artists {
		if a != but {
			out = append(out, fmt.Sprintf("artist %d, %s", a.ArtistID, a.Name))
		}
	}
	return strings.Join(out, " and ")
}

func (d *decider) decideAlbum(album *ourAlbum) {
	r := d.report
	r.Counts.Albums++
	their := d.theirs.Albums[album.ReleaseGroupID]
	if their == nil {
		r.Counts.AlbumsNotInDownload++
		r.NotInDownload = append(r.NotInDownload, album.Album)
		return
	}
	if their.MBID != album.ReleaseGroupID {
		r.Counts.AlbumsWithOldID++
	}
	if len(their.Credits) > 1 {
		r.Counts.AlbumsBySeveral++
	}
	if slices.ContainsFunc(their.Credits, mbdump.CreditedArtist.IsSpecialPurpose) {
		r.Counts.AlbumsByVarious++
	}
	d.noteJointEntries(album, their)
	reading := mbtool.ReadCredit(their.Credits)
	now, albumHeld := d.creditedNow(album, their)
	switch {
	case reading.Unclear:
		albumHeld[credits.UnclearWord] = fmt.Sprintf("the joining word %q is not in the rule", reading.UnclearWord)
	case reading.Unconfirmed != "":
		albumHeld[credits.UnconfirmedWord] = fmt.Sprintf("the joining word %q is not in the rule, and is read here as joining equals", reading.Unconfirmed)
	}

	seen := map[string]bool{}
	for i, c := range their.Credits {
		if c.IsSpecialPurpose() || seen[c.MBID] {
			continue
		}
		seen[c.MBID] = true
		role := mbtool.CreditRole{Word: reading.UnclearWord}
		if !reading.Unclear {
			role = reading.Roles[i]
		}
		holders := d.holders[c.MBID]
		if len(holders) == 0 {
			holders = d.artistsWithoutID(c)
		}
		if len(holders) == 0 {
			r.Counts.NotOurs++
			continue
		}
		if has := slices.IndexFunc(album.credited, func(now ourCredit) bool { return slices.Contains(holders, now.artist) }); has >= 0 {
			r.Counts.AlreadyCredited++
			if roles := album.credited[has].roles; role.Role != "" && reading.Unconfirmed == "" && !slices.Contains(roles, string(role.Role)) {
				r.Counts.RolesDiffer[strings.Join(roles, "+")+", "+string(role.Role)]++
			}
			continue
		}
		for _, a := range holders {
			missing := credits.Credit{Album: album.Album, Artist: a.Artist, Role: string(role.Role), Word: role.Word, Position: i, CreditedNow: now,
				MusicBrainz: credits.MusicBrainz{ReleaseGroupID: their.MBID, Title: their.Title, TitleDiffers: nameKey(album.Title) != nameKey(their.Title),
					SecondaryTypes: append([]string{}, their.SecondaryTypes...), Credit: mbdump.CreditText(their.Credits),
					ArtistID: c.MBID, Name: c.Name, CreditedAs: c.CreditedAs, Disambiguation: c.Disambiguation,
					NameDiffers: !isNamed(a, c)}}
			if reading.Unconfirmed != "" {
				missing.Word = reading.Unconfirmed
			}
			held := d.holdArtist(a, c, album)
			for _, reason := range credits.Reasons {
				why, ok := held[reason]
				if !ok {
					why, ok = albumHeld[reason]
				}
				if ok {
					missing.Reasons, missing.Why = append(missing.Reasons, reason), append(missing.Why, why)
				}
			}
			d.found = append(d.found, foundCredit{Credit: missing, rank: a.rank})
		}
	}
}

func isNamed(a *ourArtist, c mbdump.CreditedArtist) bool {
	return nameKey(a.Name) == nameKey(c.Name) || nameKey(a.Name) == nameKey(c.CreditedAs)
}

// artistsWithoutID are ours with the name of a credited artist and no id.
func (d *decider) artistsWithoutID(c mbdump.CreditedArtist) []*ourArtist {
	found := slices.Clone(d.namedOnly[nameKey(c.Name)])
	if nameKey(c.CreditedAs) != nameKey(c.Name) {
		found = append(found, d.namedOnly[nameKey(c.CreditedAs)]...)
	}
	return found
}

// creditedNow describes the artists the album has, and says what about them or
// the album holds back everything else on it.
func (d *decider) creditedNow(album *ourAlbum, their *mbdump.AlbumCredit) ([]credits.CreditedNow, holding) {
	now, held := []credits.CreditedNow{}, holding{}
	known := len(album.credited) == 0
	var unsafe []string
	for _, c := range album.credited {
		inCredit := c.artist.MBID != "" && slices.ContainsFunc(their.Credits, func(t mbdump.CreditedArtist) bool { return t.MBID == d.current(c.artist.MBID) })
		now = append(now, credits.CreditedNow{ArtistID: c.artist.ArtistID, Name: c.artist.Name, Roles: c.roles, InCredit: inCredit})
		// Without an id, the name is all there is to tell the act by.
		known = known || inCredit || isJointEntry(c.artist, their) ||
			c.artist.MBID == "" && slices.ContainsFunc(their.Credits, func(t mbdump.CreditedArtist) bool { return isNamed(c.artist, t) })
		against := d.unsafe(c.artist)
		for _, reason := range slices.Sorted(maps.Keys(against)) {
			unsafe = append(unsafe, against[reason])
		}
	}
	if len(unsafe) > 0 {
		held[credits.AlbumUnsafe] = strings.Join(unsafe, "; ")
	}
	if !known {
		held[credits.AlbumMismatch] = "MusicBrainz credits none of the artists that the album has here"
	}
	if album.Type == string(catalogm.ReleaseTypeCompilation) || slices.Contains(their.SecondaryTypes, compilationType) {
		held[credits.Compilation] = "the album is a compilation"
	}
	return now, held
}

// holdArtist says what about the missing artist holds the credit back.
func (d *decider) holdArtist(a *ourArtist, c mbdump.CreditedArtist, album *ourAlbum) holding {
	held := d.unsafe(a)
	if a.MBID == "" {
		held[credits.NoID] = "our artist has the name, but no MusicBrainz id"
	}
	for _, now := range album.credited {
		if isNamed(now.artist, c) || nameKey(now.artist.Name) == nameKey(a.Name) {
			held[credits.SameName] = fmt.Sprintf("the album has artist %d, %s", now.artist.ArtistID, now.artist.Name)
		}
	}
	return held
}

// isJointEntry reports whether an artist of ours is the whole credit of an album
// by several artists.
func isJointEntry(a *ourArtist, their *mbdump.AlbumCredit) bool {
	if len(their.Credits) < 2 {
		return false
	}
	own := slices.Clone(their.Credits)
	for i := range own {
		own[i].CreditedAs = own[i].Name
	}
	return nameKey(a.Name) == nameKey(mbdump.CreditText(their.Credits)) || nameKey(a.Name) == nameKey(mbdump.CreditText(own))
}

func (d *decider) noteJointEntries(album *ourAlbum, their *mbdump.AlbumCredit) {
	held := false
	for _, c := range album.credited {
		if !isJointEntry(c.artist, their) {
			continue
		}
		held = true
		entry := d.joint[c.artist.ArtistID]
		if entry == nil {
			entry = &credits.JointEntry{ArtistID: c.artist.ArtistID, Name: c.artist.Name}
			d.joint[c.artist.ArtistID] = entry
		}
		entry.Albums = append(entry.Albums, album.Album)
	}
	if held {
		d.report.Counts.AlbumsOfJointEntry++
	}
}
