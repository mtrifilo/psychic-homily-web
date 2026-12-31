package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// compilationType is what MusicBrainz calls a compilation.
const compilationType = "Compilation"

// exclusions are the reasons not to trust an artist's id or a release, by our id.
type exclusions struct{ artists, releases map[uint][]string }

// decider compares our albums with the download and collects the report.
type decider struct {
	theirs   *mbdump.AlbumCredits
	excluded exclusions
	// holders lists our artists by the current id they have, and byName those with
	// no id to trust, by mbtool.NameKey.
	holders, byName map[string][]*ourArtist

	found  map[*ourArtist][]credits.Credit
	joint  map[*ourArtist][]credits.Album
	report *credits.Report
}

// holding is why a credit is held back, in words.
type holding map[credits.Reason]string

// decideAll fills in the lists of r and the counts of what it passes over. The
// lists keep the order of artists, and for one artist that of albums.
func decideAll(r *credits.Report, artists []*ourArtist, albums []*ourAlbum, theirs *mbdump.AlbumCredits, excluded exclusions) {
	d := decider{theirs: theirs, excluded: excluded, holders: map[string][]*ourArtist{}, byName: map[string][]*ourArtist{},
		found: map[*ourArtist][]credits.Credit{}, joint: map[*ourArtist][]credits.Album{}, report: r}
	r.Proposed, r.Held, r.NotInDownload, r.JointEntries = []credits.Credit{}, []credits.Credit{}, []credits.Album{}, []credits.JointEntry{}
	r.Counts.RolesDiffer = map[string]int{}
	gone, releasesUnread := maps.Clone(excluded.artists), maps.Clone(excluded.releases)
	for _, a := range artists {
		delete(gone, a.ArtistID)
		if a.MBID == "" {
			continue
		}
		if theirs.Artists[a.MBID] == "" {
			r.Counts.ArtistIDsUnknown++
		}
		d.holders[d.current(a.MBID)] = append(d.holders[d.current(a.MBID)], a)
	}
	for _, a := range artists {
		if len(d.againstID(a)) > 0 {
			d.byName[mbtool.NameKey(a.Name)] = append(d.byName[mbtool.NameKey(a.Name)], a)
		}
	}
	r.ExcludedGone = append([]uint{}, slices.Sorted(maps.Keys(gone))...)
	for _, album := range albums {
		delete(releasesUnread, album.ReleaseID)
		d.decideAlbum(album)
	}
	r.ExcludedReleasesUnread = append([]uint{}, slices.Sorted(maps.Keys(releasesUnread))...)
	for _, a := range artists {
		for _, c := range d.found[a] {
			if len(c.Reasons) == 0 {
				r.Proposed = append(r.Proposed, c)
			} else {
				r.Held = append(r.Held, c)
			}
		}
		if held := d.joint[a]; len(held) > 0 {
			r.JointEntries = append(r.JointEntries, credits.JointEntry{ArtistID: a.ArtistID, Name: a.Name, Albums: held})
		}
	}
}

// current is the id that replaced a merged one. One that the download lacks
// stays as it is, so that two artists of ours with it still share it.
func (d *decider) current(id string) string { return cmp.Or(d.theirs.Artists[id], id) }

// unsafe says why the MusicBrainz id of one of our artists proves nothing, by
// SharedID and Excluded. It is empty when nothing is known against it.
func (d *decider) unsafe(a *ourArtist) holding {
	held := holding{}
	if a.MBID != "" {
		if holders := d.holders[d.current(a.MBID)]; len(holders) > 1 {
			held[credits.SharedID] = fmt.Sprintf("the id of artist %d, %s, is also on %s", a.ArtistID, a.Name, describe(holders, a))
		}
	}
	if reasons, ok := d.excluded.artists[a.ArtistID]; ok {
		held[credits.Excluded] = fmt.Sprintf("artist %d, %s, is excluded: %s", a.ArtistID, a.Name, strings.Join(reasons, "; "))
	}
	return held
}

// againstID is unsafe, and also NoID and UnknownID: an artist with one of these
// can be told only by the name. They do not make an album unsafe, since nothing
// shows that the artist is the wrong act.
func (d *decider) againstID(a *ourArtist) holding {
	held := d.unsafe(a)
	switch {
	case a.MBID == "":
		held[credits.NoID] = "our artist has the name, but no MusicBrainz id"
	case d.theirs.Artists[a.MBID] == "":
		held[credits.UnknownID] = "our artist has the name, and an id that the download lacks"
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
	reading := mbtool.ReadCredit(their.Credits)
	now, albumHeld := d.creditedNow(album, their)
	switch {
	case reading.Roles != nil:
	case reading.RolesIfConfirmed != nil:
		albumHeld[credits.UnconfirmedWord] = fmt.Sprintf("the joining word %q is not in the rule, and is read here as joining equals", reading.HeldWord)
	default:
		albumHeld[credits.UnclearWord] = fmt.Sprintf("the joining word %q is not in the rule", reading.HeldWord)
	}

	seen := map[string]bool{}
	for i, c := range their.Credits {
		if c.IsSpecialPurpose() || seen[c.MBID] {
			continue
		}
		seen[c.MBID] = true
		var role mbtool.CreditRole
		if reading.Roles != nil {
			role = reading.Roles[i]
		} else if reading.RolesIfConfirmed != nil {
			role = reading.RolesIfConfirmed[i]
		}
		holders := d.holders[c.MBID]
		namesakes := slices.DeleteFunc(d.named(c), func(a *ourArtist) bool { return slices.Contains(holders, a) })
		if len(holders) == 0 {
			holders, namesakes = namesakes, nil
		}
		if len(holders) == 0 {
			r.Counts.NotOurs++
			continue
		}
		if has := slices.IndexFunc(album.credited, func(now ourCredit) bool { return slices.Contains(holders, now.artist) }); has >= 0 {
			// The id or name of an unsafe artist can be another of ours, who is missing.
			others := slices.DeleteFunc(slices.Concat(holders, namesakes), func(a *ourArtist) bool {
				return slices.ContainsFunc(album.credited, func(now ourCredit) bool { return now.artist == a })
			})
			if len(others) == 0 || len(d.unsafe(album.credited[has].artist)) == 0 && d.otherWithName(album.credited[has].artist, c) == "" {
				r.Counts.AlreadyCredited++
				if roles := album.credited[has].roles; reading.Roles != nil && !slices.Contains(roles, string(role.Role)) {
					r.Counts.RolesDiffer[strings.Join(roles, "+")+", "+string(role.Role)]++
				}
				continue
			}
			holders, namesakes = others, nil
		}
		for _, a := range holders {
			missing := credits.Credit{Album: album.Album, Artist: *a, Role: string(role.Role), Word: role.Word, HeldWord: reading.HeldWord, CreditedNow: now,
				MusicBrainz: credits.MusicBrainz{ReleaseGroupID: their.MBID, Title: their.Title, TitleDiffers: mbtool.NameKey(album.Title) != mbtool.NameKey(their.Title),
					SecondaryTypes: append([]string{}, their.SecondaryTypes...), Credit: mbdump.CreditText(their.Credits), Position: i,
					ArtistID: c.MBID, Name: c.Name, CreditedAs: c.CreditedAs, Disambiguation: c.Disambiguation,
					NameDiffers: !isNamed(a, c), ByNameOnly: d.current(a.MBID) != c.MBID}}
			for _, other := range namesakes {
				missing.Namesakes = append(missing.Namesakes, credits.Namesake{ArtistID: other.ArtistID, Name: other.Name})
			}
			held := d.holdArtist(a, c, album)
			if why := d.otherWithName(a, c); why != "" {
				held[credits.OtherHasName] = why
			}
			for _, reason := range credits.Reasons {
				why, ok := held[reason]
				if !ok {
					why, ok = albumHeld[reason]
				}
				if ok {
					missing.Reasons, missing.Why = append(missing.Reasons, reason), append(missing.Why, why)
				}
			}
			d.found[a] = append(d.found[a], missing)
		}
	}
}

func isNamed(a *ourArtist, c mbdump.CreditedArtist) bool {
	return mbtool.NameKey(a.Name) == mbtool.NameKey(c.Name) || mbtool.NameKey(a.Name) == mbtool.NameKey(c.CreditedAs)
}

// looksLike is wider than isNamed: it also passes over accents, spaces and all
// punctuation, since two entries of ours for one act often differ in those.
func looksLike(a, b string) bool {
	lettersAndDigits := func(name string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return r
			}
			return -1
		}, norm.NFKD.String(mbtool.NameKey(name)))
	}
	bare := lettersAndDigits(a)
	return mbtool.NameKey(a) == mbtool.NameKey(b) || bare != "" && bare == lettersAndDigits(b)
}

// named are ours with the name of a credited artist and no id to trust.
func (d *decider) named(c mbdump.CreditedArtist) []*ourArtist {
	found := slices.Clone(d.byName[mbtool.NameKey(c.Name)])
	if mbtool.NameKey(c.CreditedAs) != mbtool.NameKey(c.Name) {
		found = append(found, d.byName[mbtool.NameKey(c.CreditedAs)]...)
	}
	return found
}

// otherWithName says who of ours has the credited name when a, who has the id,
// does not: the id may be on the wrong one of them. Else it is empty.
func (d *decider) otherWithName(a *ourArtist, c mbdump.CreditedArtist) string {
	others := d.named(c)
	if len(others) == 0 || isNamed(a, c) {
		return ""
	}
	return fmt.Sprintf("artist %d, %s, does not have the credited name, and %s does", a.ArtistID, a.Name, describe(others, a))
}

// creditedNow describes the artists the album has, notes the joint entries among
// them, and says what about them or the album holds back everything else on it.
func (d *decider) creditedNow(album *ourAlbum, their *mbdump.AlbumCredit) ([]credits.CreditedNow, holding) {
	now, held := []credits.CreditedNow{}, holding{}
	byJointEntry := false
	var unsafe, unconfirmed []string
	for _, c := range album.credited {
		id := d.current(c.artist.MBID)
		at := slices.IndexFunc(their.Credits, func(t mbdump.CreditedArtist) bool { return t.MBID == id })
		inCredit := id != "" && at >= 0
		now = append(now, credits.CreditedNow{ArtistID: c.artist.ArtistID, Name: c.artist.Name, Roles: c.roles, InCredit: inCredit})
		if inCredit {
			if why := d.otherWithName(c.artist, their.Credits[at]); why != "" {
				unsafe = append(unsafe, why)
			}
		}
		// One with an id is an act, not a joint entry.
		switch joint := c.artist.MBID == "" && isJointEntry(c.artist, their); {
		case joint:
			d.joint[c.artist] = append(d.joint[c.artist], album.Album)
			byJointEntry = true
		case !inCredit:
			unconfirmed = append(unconfirmed, fmt.Sprintf("artist %d, %s", c.artist.ArtistID, c.artist.Name))
		}
		against := d.unsafe(c.artist)
		for _, reason := range slices.Sorted(maps.Keys(against)) {
			unsafe = append(unsafe, against[reason])
		}
	}
	if byJointEntry {
		d.report.Counts.AlbumsOfJointEntry++
	}
	if reasons, ok := d.excluded.releases[album.ReleaseID]; ok {
		held[credits.AlbumExcluded] = "the album is excluded: " + strings.Join(reasons, "; ")
	}
	if len(unsafe) > 0 {
		held[credits.AlbumUnsafe] = strings.Join(unsafe, "; ")
	}
	if len(album.credited) == 0 {
		held[credits.AlbumUnconfirmed] = "the album has no artist here"
	} else if len(unconfirmed) > 0 {
		held[credits.AlbumUnconfirmed] = "MusicBrainz does not credit the id of " + strings.Join(unconfirmed, " and ") + ", whom the album has here"
	}
	if album.Type == string(catalogm.ReleaseTypeCompilation) || slices.Contains(their.SecondaryTypes, compilationType) {
		held[credits.Compilation] = "the album is a compilation"
	}
	return now, held
}

// holdArtist says what about the missing artist holds the credit back.
func (d *decider) holdArtist(a *ourArtist, c mbdump.CreditedArtist, album *ourAlbum) holding {
	held := d.againstID(a)
	for _, now := range album.credited {
		if slices.ContainsFunc([]string{a.Name, c.Name, c.CreditedAs}, func(name string) bool { return looksLike(now.artist.Name, name) }) {
			held[credits.SameName] = fmt.Sprintf("the album has artist %d, %s", now.artist.ArtistID, now.artist.Name)
		}
	}
	return held
}

// isJointEntry reports whether an artist of ours is two or more of the artists of
// a credit under one name: it has their names, as credited or as their own, in any
// order, and between them only words that join. The credit can name more artists,
// such as a guest.
func isJointEntry(a *ourArtist, their *mbdump.AlbumCredit) bool {
	var credited, own []string
	for _, c := range their.Credits {
		credited, own = append(credited, mbtool.NameKey(c.CreditedAs)), append(own, mbtool.NameKey(c.Name))
	}
	name := mbtool.NameKey(a.Name)
	// A band whose whole name is credited is itself.
	return !slices.Contains(slices.Concat(credited, own), name) && (joins(name, credited) || joins(name, own))
}

// joins reports whether name is one of names, a text that joins, another of names
// and so on. A name of its own is not enough for isJointEntry, which rules it out.
func joins(name string, names []string) bool {
	for i, first := range names {
		rest, found := strings.CutPrefix(name, first)
		if !found || first == "" {
			continue
		}
		if rest == "" {
			return true
		}
		others := slices.Delete(slices.Clone(names), i, i+1)
		for end := range rest {
			if mbtool.JoinsNames(rest[:end]) && joins(rest[end:], others) {
				return true
			}
		}
	}
	return false
}
