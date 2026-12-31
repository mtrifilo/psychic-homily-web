package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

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
	theirs           *mbdump.AlbumCredits
	ids              *mbtool.ArtistIDs
	excludedReleases map[uint][]string

	found  map[*ourArtist][]credits.Credit
	joint  map[*ourArtist][]credits.Album
	report *credits.Report
}

// holding is why a credit is held back, in words.
type holding map[credits.Reason]string

// inOrder gives the reasons in the order of credits.Reasons, and the words of each.
// One missing there is left out, which would turn a held credit into a proposal.
func (h holding) inOrder() (reasons []credits.Reason, why []string) {
	for _, reason := range credits.Reasons {
		if text, ok := h[reason]; ok {
			reasons, why = append(reasons, reason), append(why, text)
		}
	}
	return reasons, why
}

// decideAll fills in the lists of r and the counts of what it passes over. The
// lists keep the order of artists, and for one artist that of albums.
func decideAll(r *credits.Report, artists []*ourArtist, albums []*ourAlbum, theirs *mbdump.AlbumCredits, excluded exclusions) error {
	d := decider{theirs: theirs, ids: mbtool.NewArtistIDs(artists, theirs.Artists, excluded.artists), excludedReleases: excluded.releases,
		found: map[*ourArtist][]credits.Credit{}, joint: map[*ourArtist][]credits.Album{}, report: r}
	r.Proposed, r.Held, r.NotInDownload, r.JointEntries = []credits.Credit{}, []credits.Credit{}, []credits.Album{}, []credits.JointEntry{}
	r.Counts.RolesDiffer = map[string]int{}
	r.Counts.ArtistIDsUnknown = d.ids.Unknown
	releasesUnread := maps.Clone(excluded.releases)
	for _, album := range albums {
		delete(releasesUnread, album.ReleaseID)
		if err := d.decideAlbum(album); err != nil {
			return err
		}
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
	return nil
}

// holdingOf is what is known against an id, as reasons to hold a credit back.
func holdingOf(doubts map[mbtool.IDDoubt]string) holding {
	held := holding{}
	for doubt, why := range doubts {
		held[credits.Reason(doubt)] = why
	}
	return held
}

func (d *decider) decideAlbum(album *ourAlbum) error {
	r := d.report
	r.Counts.Albums++
	their := d.theirs.Albums[album.ReleaseGroupID]
	if their == nil {
		r.Counts.AlbumsNotInDownload++
		r.NotInDownload = append(r.NotInDownload, album.Album)
		return nil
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
		holders := d.ids.Holders(c.MBID)
		namesakes := slices.DeleteFunc(d.ids.Named(c), func(a *ourArtist) bool { return slices.Contains(holders, a) })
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
			if len(others) == 0 || len(d.ids.WrongAct(album.credited[has].artist)) == 0 && d.ids.OtherWithName(album.credited[has].artist, c) == "" {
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
					NameDiffers: !a.IsNamed(c), ByNameOnly: d.ids.Current(a.MBID) != c.MBID}}
			for _, other := range namesakes {
				missing.Namesakes = append(missing.Namesakes, credits.Namesake{ArtistID: other.ArtistID, Name: other.Name})
			}
			held := d.holdArtist(a, c, album)
			if why := d.ids.OtherWithName(a, c); why != "" {
				held[credits.OtherHasName] = why
			}
			for reason, why := range albumHeld {
				if _, ok := held[reason]; !ok {
					held[reason] = why
				}
			}
			if missing.Reasons, missing.Why = held.inOrder(); len(missing.Reasons) != len(held) {
				return fmt.Errorf("the credit of artist %d on release %d is held back for a reason that credits.Reasons lacks: %v", a.ArtistID, album.ReleaseID, held)
			}
			d.found[a] = append(d.found[a], missing)
		}
	}
	return nil
}

// creditedNow describes the artists the album has, notes the joint entries among
// them, and says what about them or the album holds back everything else on it.
func (d *decider) creditedNow(album *ourAlbum, their *mbdump.AlbumCredit) ([]credits.CreditedNow, holding) {
	now, held := []credits.CreditedNow{}, holding{}
	byJointEntry := false
	var unsafe, unconfirmed []string
	for _, c := range album.credited {
		id := d.ids.Current(c.artist.MBID)
		at := slices.IndexFunc(their.Credits, func(t mbdump.CreditedArtist) bool { return t.MBID == id })
		inCredit := id != "" && at >= 0
		now = append(now, credits.CreditedNow{ArtistID: c.artist.ArtistID, Name: c.artist.Name, MBID: c.artist.MBID, Roles: c.roles, InCredit: inCredit})
		if inCredit {
			if why := d.ids.OtherWithName(c.artist, their.Credits[at]); why != "" {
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
		against := d.ids.WrongAct(c.artist)
		for _, reason := range slices.Sorted(maps.Keys(against)) {
			unsafe = append(unsafe, against[reason])
		}
	}
	if byJointEntry {
		d.report.Counts.AlbumsOfJointEntry++
	}
	if reasons, ok := d.excludedReleases[album.ReleaseID]; ok {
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
	held := holdingOf(d.ids.Doubts(a))
	for _, now := range album.credited {
		if slices.ContainsFunc([]string{a.Name, c.Name, c.CreditedAs}, func(name string) bool { return mbtool.LooseKey(now.artist.Name) == mbtool.LooseKey(name) }) {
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
