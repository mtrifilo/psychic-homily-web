package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// typeOf is what we call the MusicBrainz primary types that are imported.
var typeOf = map[string]catalogm.ReleaseType{"Album": catalogm.ReleaseTypeLP, "EP": catalogm.ReleaseTypeEP}

const (
	officialStatus = "Official"
	bootleg        = "Bootleg"
	pseudoRelease  = "Pseudo-Release"
	// Years outside of these are mistakes.
	minYear, maxYear = 1900, 2100
)

type exclusions struct{ artists, releases map[uint][]string }

// candidate is a release group of the right type that we may lack.
type candidate struct {
	mbdump.FoundAlbum
	*mbdump.AlbumCredit
}

// decider compares the download with our releases and collects the report.
type decider struct {
	ours     ours
	ids      *mbtool.ArtistIDs
	excluded exclusions
	now      time.Time

	// place is each artist's position in the order of the report, by id.
	place map[uint]int
	// had gives our releases by the current id they have.
	had map[string]*ourRelease
	// byArtist gives an artist's releases, and byArtistName those of all our
	// artists with a name, by mbtool.NameKey.
	byArtist     map[uint][]*ourRelease
	byArtistName map[string][]*ourRelease
	// byNobody are the releases without an artist and without an id that the
	// download has.
	byNobody []*ourRelease
	// unknown are the releases without an id that the download has.
	unknown map[*ourRelease]bool
	titles  map[*ourRelease][]string
	// artistNames has the mbtool.NameKey of every artist of ours.
	artistNames map[string]bool
	matches     map[string][]albums.LabelMatch
	rows        map[albums.LabelMatch]*albums.LabelRow

	report *albums.Report
}

func newDecider(r *albums.Report, from ours, found *mbdump.FoundAlbums, theirs *mbdump.AlbumCredits, excluded exclusions) *decider {
	d := &decider{ours: from, ids: mbtool.NewArtistIDs(from.artists, theirs.Artists, excluded.artists), excluded: excluded, now: r.GeneratedAt,
		place: map[uint]int{}, had: map[string]*ourRelease{}, byArtist: map[uint][]*ourRelease{}, byArtistName: map[string][]*ourRelease{},
		unknown: map[*ourRelease]bool{}, titles: map[*ourRelease][]string{}, artistNames: map[string]bool{},
		matches: newOurLabels(from.labels).match(found.Labels), rows: map[albums.LabelMatch]*albums.LabelRow{}, report: r}
	r.Proposed, r.Held, r.ByStrangers, r.Labels, r.LabelsNotFound = []albums.Album{}, []albums.Album{}, []albums.StrangerAlbum{}, []albums.LabelRow{}, []albums.OurLabel{}
	r.ExcludedGone = d.ids.ExcludedGone
	c := &r.Counts
	c.OtherTypes, c.ArtistsDoubted = map[string]int{}, map[mbtool.IDDoubt]int{}
	c.Artists, c.Releases = len(from.artists), len(from.releases)
	for i, a := range from.artists {
		d.place[a.ArtistID] = i
		d.artistNames[mbtool.NameKey(a.Name)] = true
		doubts := d.ids.Doubts(a)
		if len(doubts) == 0 {
			c.ArtistsSafe++
		}
		for doubt := range doubts {
			c.ArtistsDoubted[doubt]++
		}
	}
	releasesGone := maps.Clone(excluded.releases)
	for _, release := range from.releases {
		delete(releasesGone, release.ReleaseID)
		d.titles[release] = titleWords(release.Title)
		their := theirs.Albums[release.ReleaseGroupID]
		switch {
		case release.ReleaseGroupID == "":
			c.ReleasesWithoutID++
		case their == nil:
			c.ReleasesUnknownID++
		}
		if their != nil {
			d.had[their.MBID] = release
		} else {
			d.unknown[release] = true
			if len(release.artists) == 0 {
				d.byNobody = append(d.byNobody, release)
			}
		}
		names := map[string]bool{}
		for _, a := range release.artists {
			d.byArtist[a.ArtistID] = append(d.byArtist[a.ArtistID], release)
			names[mbtool.NameKey(a.Name)] = true
		}
		for name := range names {
			d.byArtistName[name] = append(d.byArtistName[name], release)
		}
	}
	r.ExcludedReleasesGone = append([]uint{}, slices.Sorted(maps.Keys(releasesGone))...)
	d.labelRows(found.Labels)
	return d
}

func (d *decider) labelRows(theirs []mbdump.Label) {
	inDownload := map[uint]bool{}
	for _, l := range theirs {
		for _, m := range d.matches[l.MBID] {
			inDownload[m.LabelID] = true
			d.rows[m] = &albums.LabelRow{LabelMatch: m, Type: l.Type, Disambiguation: l.Disambiguation, Proposed: map[albums.Era]int{}}
		}
	}
	for _, l := range d.ours.labels {
		if !inDownload[l.LabelID] {
			d.report.LabelsNotFound = append(d.report.LabelsNotFound, l)
		}
	}
}

// choose keeps the albums and EPs without a secondary type that are by an artist
// with a safe id and not here, or on a label like one of ours. It counts the
// others that are by such an artist.
func (d *decider) choose(found []mbdump.FoundAlbum, theirs *mbdump.AlbumCredits) []candidate {
	c := &d.report.Counts
	var out []candidate
	for _, f := range found {
		album := theirs.Albums[f.MBID]
		byUs := d.isBySafeArtist(album)
		if byUs {
			c.Credited++
		}
		if !byUs && !f.ByLabel {
			continue
		}
		had := d.had[album.MBID]
		if had != nil && len(d.excluded.releases[had.ReleaseID]) > 0 {
			had = nil
		}
		switch {
		case typeOf[f.PrimaryType] == "":
			if byUs {
				c.OtherTypes[cmp.Or(f.PrimaryType, "none")]++
			}
			continue
		case len(album.SecondaryTypes) > 0:
			if byUs {
				c.SecondaryType++
			}
			continue
		case byUs && had != nil:
			c.Had++
			if !f.ByLabel {
				continue
			}
		}
		out = append(out, candidate{FoundAlbum: f, AlbumCredit: album})
	}
	return out
}

func (d *decider) isBySafeArtist(album *mbdump.AlbumCredit) bool {
	return slices.ContainsFunc(album.Credits, func(c mbdump.CreditedArtist) bool { return d.safeHolder(c) != nil })
}

// safeHolder is our artist who is the credited one for certain, or nil.
func (d *decider) safeHolder(c mbdump.CreditedArtist) *ourArtist {
	if holders := d.ids.Holders(c.MBID); len(holders) == 1 && len(d.ids.Doubts(holders[0])) == 0 && !c.IsSpecialPurpose() {
		return holders[0]
	}
	return nil
}

// decide sorts the candidates into the lists of the report. pressingsOf gives all
// pressings of a release group.
func (d *decider) decide(candidates []candidate, pressingsOf func(releaseGroup string) ([]*mbdump.Pressing, error)) error {
	r := d.report
	for _, c := range candidates {
		all, err := pressingsOf(c.AlbumCredit.MBID)
		if err != nil {
			return err
		}
		counted := slices.DeleteFunc(slices.Clone(all), func(p *mbdump.Pressing) bool { return p.Status == bootleg || p.Status == pseudoRelease })
		had := d.had[c.AlbumCredit.MBID]
		here := had != nil && len(d.excluded.releases[had.ReleaseID]) == 0
		byUs := d.isBySafeArtist(c.AlbumCredit)
		lacking := byUs && !here
		if len(counted) == 0 {
			switch {
			case lacking && len(all) == 0:
				r.Counts.NoPressing++
			case lacking:
				r.Counts.NothingButBootlegs++
			}
			continue
		}
		first := firstOfficial(counted)
		date := dateOf(first)
		era := d.eraOf(date)
		label := labelOf(counted, d.matches, func(name string) bool { return d.isActName(name, c.Credits) })
		strangers := d.isByStrangers(c.Credits)
		if era == albums.New {
			for _, m := range label.Candidates {
				row := d.rows[m]
				row.New++
				switch {
				case here:
					row.NewHere++
				case strangers:
					row.NewByStrangers++
				case !byUs:
					row.NewByDoubted++
				}
			}
			if !here && strangers && len(label.Candidates) > 0 {
				r.ByStrangers = append(r.ByStrangers, albums.StrangerAlbum{ReleaseGroupID: c.AlbumCredit.MBID, Title: c.Title, Type: string(typeOf[c.PrimaryType]),
					Date: date, Credit: mbdump.CreditText(c.Credits), Labels: label.Candidates})
			}
		}
		if !lacking {
			continue
		}
		album := albums.Album{ReleaseGroupID: c.AlbumCredit.MBID, Title: c.Title, Type: string(typeOf[c.PrimaryType]), Era: era, Date: date,
			Credit: mbdump.CreditText(c.Credits), Pressings: countPressings(all), Label: label}
		album.Announceable, album.NotAnnounceable = catalogm.ReleaseAnnounceable(&catalogm.Release{ReleaseDate: date.ReleaseDate, ReleaseYear: date.ReleaseYear}, d.now)
		held := d.readCredit(&album, c.Credits)
		if had != nil {
			held[albums.OnExcludedRelease] = fmt.Sprintf("release %d, %s, has its id and is excluded: %s", had.ReleaseID, had.Title, strings.Join(d.excluded.releases[had.ReleaseID], "; "))
		}
		if album.Pressings.Official == 0 {
			held[albums.NoOfficialPressing] = fmt.Sprintf("its pressings are %s", describeCounts(album.Pressings.Other))
		}
		if why := mayBeOlder(album, first, counted); why != "" {
			held[albums.UncertainDate] = why
		}
		if d.compareTitles(&album, c.Credits); len(album.PossibleMatches) > 0 {
			var names []string
			for _, m := range album.PossibleMatches {
				names = append(names, fmt.Sprintf("release %d, %s", m.ReleaseID, m.Title))
			}
			held[albums.PossibleMatch] = "we have " + strings.Join(names, " and ") + ", without a MusicBrainz id to compare"
		}
		for _, reason := range albums.Reasons {
			if why, ok := held[reason]; ok {
				album.Reasons, album.Why = append(album.Reasons, reason), append(album.Why, why)
			}
		}
		if len(album.Reasons) > 0 {
			r.Held = append(r.Held, album)
			if era == albums.New {
				for _, m := range label.Candidates {
					d.rows[m].NewHeld++
				}
			}
			continue
		}
		r.Proposed = append(r.Proposed, album)
		for _, m := range label.Candidates {
			d.rows[m].Proposed[era]++
		}
	}
	noteSameTitles(r.Proposed, r.Held)
	d.sort(r.Proposed)
	d.sort(r.Held)
	slices.SortFunc(r.ByStrangers, func(a, b albums.StrangerAlbum) int {
		return cmp.Or(strings.Compare(a.Date.Value, b.Date.Value), strings.Compare(a.Title, b.Title), strings.Compare(a.ReleaseGroupID, b.ReleaseGroupID))
	})
	for _, row := range d.rows {
		r.Labels = append(r.Labels, *row)
	}
	slices.SortFunc(r.Labels, func(a, b albums.LabelRow) int {
		return cmp.Or(cmp.Compare(a.LabelID, b.LabelID), cmp.Compare(b.New, a.New), strings.Compare(a.MBID, b.MBID))
	})
	return nil
}

// firstOfficial is the earliest plausible date of the official pressings.
func firstOfficial(pressings []*mbdump.Pressing) mbdump.Date {
	var first mbdump.Date
	for _, p := range pressings {
		if p.Status == officialStatus && isPlausible(p.Date) && p.Date.Before(first) {
			first = p.Date
		}
	}
	return first
}

func isPlausible(d mbdump.Date) bool { return d.Year >= minYear && d.Year <= maxYear }

func dateOf(first mbdump.Date) albums.Date {
	out := albums.Date{Value: first.String(), Precision: first.Precision()}
	if first.Year != 0 {
		out.ReleaseYear = &first.Year
	}
	if out.Precision == mbdump.FullDate {
		out.ReleaseDate = &out.Value
	}
	return out
}

func (d *decider) eraOf(date albums.Date) albums.Era {
	switch {
	case date.ReleaseYear == nil:
		return albums.Undated
	case *date.ReleaseYear >= d.report.NewFromYear:
		return albums.New
	}
	return albums.Older
}

func countPressings(all []*mbdump.Pressing) albums.Pressings {
	out := albums.Pressings{Other: map[string]int{}}
	var other mbdump.Date
	for _, p := range all {
		if p.Status == officialStatus {
			out.Official++
			if !isPlausible(p.Date) {
				out.OfficialUndated++
			}
			continue
		}
		out.Other[cmp.Or(p.Status, "none")]++
		if p.Status != bootleg && p.Status != pseudoRelease && isPlausible(p.Date) && p.Date.Before(other) {
			other = p.Date
		}
	}
	out.EarliestOther = other.String()
	return out
}

func describeCounts(counts map[string]int) string {
	var out []string
	for _, name := range mbtool.SortedKeys(counts) {
		out = append(out, fmt.Sprintf("%d of status %s", counts[name], name))
	}
	return strings.Join(out, ", ")
}

// mayBeOlder says why an album of the era New can be older than first, its first
// official date. Else it is empty.
func mayBeOlder(album albums.Album, first mbdump.Date, counted []*mbdump.Pressing) string {
	if album.Era != albums.New {
		return ""
	}
	if n := album.Pressings.OfficialUndated; n > 0 {
		return fmt.Sprintf("%d of its %d official pressings have no date", n, album.Pressings.Official)
	}
	for _, p := range counted {
		if isPlausible(p.Date) && p.Date.Year < first.Year {
			return fmt.Sprintf("a pressing of status %s is dated %s", cmp.Or(p.Status, "none"), p.Date)
		}
	}
	return ""
}

// isActName reports whether a label's name is that of an artist of ours or of one
// credited on the album, as on a self-release.
func (d *decider) isActName(label string, credits []mbdump.CreditedArtist) bool {
	key := mbtool.NameKey(label)
	return d.artistNames[key] || slices.ContainsFunc(credits, func(c mbdump.CreditedArtist) bool {
		return key == mbtool.NameKey(c.Name) || key == mbtool.NameKey(c.CreditedAs)
	})
}

// isByStrangers reports whether the credit names somebody and none of ours, also
// not one who can be told only by the name.
func (d *decider) isByStrangers(credits []mbdump.CreditedArtist) bool {
	somebody := false
	for _, c := range credits {
		if c.IsSpecialPurpose() {
			continue
		}
		somebody = true
		if len(d.ids.Holders(c.MBID)) > 0 || len(d.ids.Named(c)) > 0 {
			return false
		}
	}
	return somebody
}

// readCredit fills in who is credited, and says what about them holds the album
// back.
func (d *decider) readCredit(album *albums.Album, credits []mbdump.CreditedArtist) map[albums.Reason]string {
	held := map[albums.Reason]string{}
	reading := mbtool.ReadCredit(credits)
	roles := reading.Roles
	if roles == nil {
		album.HeldWord = reading.HeldWord
		if roles = reading.RolesIfConfirmed; roles != nil {
			held[albums.UnconfirmedWord] = fmt.Sprintf("the joining word %q is not in the rule, and is read here as joining equals", reading.HeldWord)
		} else {
			held[albums.UnclearWord] = fmt.Sprintf("the joining word %q is not in the rule", reading.HeldWord)
			roles = make([]mbtool.CreditRole, len(credits))
		}
	}
	album.Artists, album.NotOurs = []albums.Artist{}, []albums.Stranger{}
	onlyGuests := true
	seen := map[string]bool{}
	for i, c := range credits {
		if c.IsSpecialPurpose() || seen[c.MBID] {
			continue
		}
		seen[c.MBID] = true
		role := string(roles[i].Role)
		if a := d.safeHolder(c); a != nil {
			album.Artists = append(album.Artists, albums.Artist{OurArtist: *a, Role: role, Position: i, CreditedAs: c.CreditedAs,
				TheirID: c.MBID, TheirName: c.Name, Disambiguation: c.Disambiguation, NameDiffers: !a.IsNamed(c)})
			onlyGuests = onlyGuests && role == string(catalogm.ArtistReleaseRoleFeatured)
			if why := d.ids.OtherWithName(a, c); why != "" {
				held[albums.OtherHasName] = why
			}
			continue
		}
		doubted := d.ids.Holders(c.MBID)
		if len(doubted) == 0 {
			doubted = d.ids.Named(c)
		}
		for _, a := range doubted {
			for doubt, why := range d.ids.Doubts(a) {
				held[albums.Reason(doubt)] = fmt.Sprintf("the credit names %s; artist %d, %s: %s", c.CreditedAs, a.ArtistID, a.Name, why)
			}
		}
		if len(doubted) == 0 {
			album.NotOurs = append(album.NotOurs, albums.Stranger{MBID: c.MBID, Name: c.Name, CreditedAs: c.CreditedAs, Role: role, Position: i, Disambiguation: c.Disambiguation})
		}
	}
	if onlyGuests {
		held[albums.OnlyFeatured] = "every artist of ours on it is a guest"
	}
	return held
}

// compareTitles looks through our releases by the credited artists, by a second
// entry of ours with the name of one or of the whole credit, and by nobody.
func (d *decider) compareTitles(album *albums.Album, credits []mbdump.CreditedArtist) {
	title := titleWords(album.Title)
	names := []string{mbtool.NameKey(album.Credit)}
	seen := map[*ourRelease]bool{}
	compare := func(releases []*ourRelease) {
		for _, release := range releases {
			if seen[release] {
				continue
			}
			seen[release] = true
			switch {
			case d.unknown[release] && nearTitle(title, d.titles[release]):
				album.PossibleMatches = append(album.PossibleMatches, release.Release)
			case !d.unknown[release] && sameTitle(title, d.titles[release]):
				album.SameTitle = append(album.SameTitle, release.Release)
			}
		}
	}
	for _, c := range credits {
		if c.IsSpecialPurpose() {
			continue
		}
		for _, a := range d.ids.Holders(c.MBID) {
			compare(d.byArtist[a.ArtistID])
		}
		names = append(names, mbtool.NameKey(c.Name), mbtool.NameKey(c.CreditedAs))
	}
	for _, name := range names {
		compare(d.byArtistName[name])
	}
	for _, release := range d.byNobody {
		if sameTitle(title, d.titles[release]) {
			album.PossibleMatches = append(album.PossibleMatches, release.Release)
		}
	}
	for _, list := range [][]albums.Release{album.PossibleMatches, album.SameTitle} {
		slices.SortFunc(list, func(a, b albums.Release) int { return cmp.Compare(a.ReleaseID, b.ReleaseID) })
	}
}

// noteSameTitles fills in SameTitleListed.
func noteSameTitles(lists ...[]albums.Album) {
	type work struct {
		artist uint
		title  string
	}
	of := map[work][]*albums.Album{}
	for _, list := range lists {
		for i := range list {
			for _, a := range list[i].Artists {
				w := work{a.ArtistID, strings.Join(titleWords(list[i].Title), "")}
				of[w] = append(of[w], &list[i])
			}
		}
	}
	for _, same := range of {
		for _, a := range same {
			for _, other := range same {
				if other != a && !slices.Contains(a.SameTitleListed, other.ReleaseGroupID) {
					a.SameTitleListed = append(a.SameTitleListed, other.ReleaseGroupID)
				}
			}
			slices.Sort(a.SameTitleListed)
		}
	}
}

// sort puts albums in the order the report promises.
func (d *decider) sort(list []albums.Album) {
	first := func(a albums.Album) int {
		at := len(d.place)
		for _, artist := range a.Artists {
			at = min(at, d.place[artist.ArtistID])
		}
		return at
	}
	slices.SortFunc(list, func(a, b albums.Album) int {
		return cmp.Or(cmp.Compare(slices.Index(albums.Eras, a.Era), slices.Index(albums.Eras, b.Era)), cmp.Compare(first(a), first(b)),
			strings.Compare(a.Date.Value, b.Date.Value), strings.Compare(a.Title, b.Title), strings.Compare(a.ReleaseGroupID, b.ReleaseGroupID))
	})
}
