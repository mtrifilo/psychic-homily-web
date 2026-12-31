package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// typeOf is what we call the MusicBrainz primary types that are imported.
var typeOf = map[string]catalogm.ReleaseType{"Album": catalogm.ReleaseTypeLP, "EP": catalogm.ReleaseTypeEP}

type exclusions struct {
	artists, releases map[uint][]string
	albums            mbtool.AlbumExclusions
}

// credit is one artist of ours on one album, by the current id of the album.
type credit struct {
	artist       uint
	releaseGroup string
}

// candidate is an album or EP by an artist of ours, or on a label like ours.
type candidate struct {
	*mbdump.AlbumCredit
	kind catalogm.ReleaseType
	// byUs is set when it credits an artist of ours with a safe id.
	byUs bool
	// had is our release with its id, or nil. here is set when it is not excluded,
	// so that we have the album.
	had  *ourRelease
	here bool
}

func (c candidate) isLacking() bool { return c.byUs && !c.here }

// decider compares the download with our releases and collects the report.
type decider struct {
	ours     ours
	ids      *mbtool.ArtistIDs
	excluded exclusions

	// place is each artist's position in the order of the report, by id.
	place map[uint]int
	// had gives our releases by the current id they have. Where several have one,
	// it is one that is not excluded, if there is any.
	had map[string]*ourRelease
	// blocked are the credits that a file of excluded albums forbids.
	blocked map[credit]bool
	// byArtist gives an artist's releases, and byArtistName those of all our
	// artists with a name, by mbtool.LooseKey.
	byArtist     map[uint][]*ourRelease
	byArtistName map[string][]*ourRelease
	// byNobody are the unmatched releases without an artist.
	byNobody []*ourRelease
	// artistNames has the mbtool.NameKey of every artist of ours.
	artistNames map[string]bool
	matches     map[string][]albums.LabelMatch
	rows        map[albums.LabelMatch]*albums.LabelRow

	report *albums.Report
}

func newDecider(r *albums.Report, from ours, labels *ourLabels, found *mbdump.FoundAlbums, theirs *mbdump.AlbumCredits, excluded exclusions) *decider {
	d := &decider{ours: from, ids: mbtool.NewArtistIDs(from.artists, theirs.Artists, excluded.artists), excluded: excluded,
		place: map[uint]int{}, had: map[string]*ourRelease{}, blocked: map[credit]bool{}, byArtist: map[uint][]*ourRelease{}, byArtistName: map[string][]*ourRelease{},
		artistNames: map[string]bool{}, matches: labels.match(found.Labels), rows: map[albums.LabelMatch]*albums.LabelRow{}, report: r}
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
		release.words = titleWords(release.Title)
		their := theirs.Albums[release.ReleaseGroupID]
		switch {
		case release.ReleaseGroupID == "":
			c.ReleasesWithoutID++
		case their == nil:
			c.ReleasesUnknownID++
		}
		if their != nil {
			if had := d.had[their.MBID]; had == nil || d.isExcluded(had) {
				d.had[their.MBID] = release
			}
		} else {
			release.unmatched = true
			if len(release.artists) == 0 {
				d.byNobody = append(d.byNobody, release)
			}
		}
		names := map[string]bool{}
		for _, a := range release.artists {
			d.byArtist[a.ArtistID] = append(d.byArtist[a.ArtistID], release)
			names[mbtool.LooseKey(a.Name)] = true
		}
		for name := range names {
			d.byArtistName[name] = append(d.byArtistName[name], release)
		}
	}
	for _, e := range excluded.albums {
		if their := theirs.Albums[e.ReleaseGroupID]; their != nil {
			d.blocked[credit{e.ArtistID, their.MBID}] = true
		} else {
			c.ExcludedAlbumsUnknown++
		}
	}
	r.ExcludedReleasesGone = append([]uint{}, slices.Sorted(maps.Keys(releasesGone))...)
	d.labelRows(found.Labels)
	return d
}

func (d *decider) isExcluded(release *ourRelease) bool {
	return len(d.excluded.releases[release.ReleaseID]) > 0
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
	counts := &d.report.Counts
	var out []candidate
	for _, f := range found {
		album := theirs.Albums[f.MBID]
		c := candidate{AlbumCredit: album, kind: typeOf[f.PrimaryType], had: d.had[album.MBID],
			byUs: slices.ContainsFunc(album.Credits, func(a mbdump.CreditedArtist) bool { return d.ids.Safe(a) != nil })}
		c.here = c.had != nil && !d.isExcluded(c.had)
		imported := c.kind != "" && len(album.SecondaryTypes) == 0
		if imported && (c.isLacking() || f.ByLabel) {
			out = append(out, c)
		}
		if !c.byUs {
			continue
		}
		counts.Credited++
		switch {
		case c.kind == "":
			counts.OtherTypes[cmp.Or(f.PrimaryType, "none")]++
		case !imported:
			counts.SecondaryType++
		case c.here:
			counts.Had++
		}
	}
	return out
}

// decide sorts the candidates into the lists of the report. pressingsOf gives all
// pressings of a release group.
func (d *decider) decide(candidates []candidate, pressingsOf func(releaseGroup string) ([]*mbdump.Pressing, error)) error {
	r := d.report
	for _, c := range candidates {
		all, err := pressingsOf(c.MBID)
		if err != nil {
			return err
		}
		real := slices.DeleteFunc(slices.Clone(all), (*mbdump.Pressing).IsUnauthorized)
		if len(real) == 0 {
			switch {
			case c.isLacking() && len(all) == 0:
				r.Counts.NoPressing++
			case c.isLacking():
				r.Counts.NothingButBootlegs++
			}
			continue
		}
		first := mbtool.ReadAlbumDate(all)
		date := dateOf(first)
		album := albums.Album{ReleaseGroupID: c.MBID, Title: c.Title, Type: string(c.kind), Era: d.eraOf(date), Date: date, Credit: mbdump.CreditText(c.Credits),
			Pressings: countPressings(all, first), Label: labelOf(real, d.matches, func(name string) bool { return d.isActName(name, c.Credits) })}
		if c.isLacking() {
			d.judge(&album, c, first)
			if len(album.Reasons) > 0 {
				r.Held = append(r.Held, album)
			} else {
				r.Proposed = append(r.Proposed, album)
			}
		}
		d.countOnLabels(album, c)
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

// judge fills in what depends on our side, for an album we lack: who of ours it
// credits, whether it is announceable, and the reasons to hold it back.
func (d *decider) judge(album *albums.Album, c candidate, first mbtool.AlbumDate) {
	album.Announceable, album.NotAnnounceable = catalogm.ReleaseAnnounceable(
		&catalogm.Release{ReleaseDate: album.Date.ReleaseDate, ReleaseYear: album.Date.ReleaseYear}, d.report.GeneratedAt)
	held := d.readCredit(album, c.Credits)
	if c.had != nil {
		held[albums.OnExcludedRelease] = fmt.Sprintf("release %d, %s, has its id and is excluded: %s", c.had.ReleaseID, c.had.Title, strings.Join(d.excluded.releases[c.had.ReleaseID], "; "))
	}
	if album.Pressings.Official == 0 {
		held[albums.NoOfficialPressing] = fmt.Sprintf("its pressings are %s", describeCounts(album.Pressings.Other))
	}
	if why := first.MayBeOlder(); why != "" && album.Era == albums.New {
		held[albums.UncertainDate] = why
	}
	if d.compareTitles(album, c.Credits); len(album.PossibleMatches) > 0 {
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
}

// countOnLabels counts an album in the rows of the labels like ours that it is on,
// and lists a new one by artists we lack.
func (d *decider) countOnLabels(album albums.Album, c candidate) {
	somebody, ours := d.whoIsOn(c.Credits)
	strangers := !c.here && somebody && !ours
	isNew := album.Era == albums.New
	for _, m := range album.Label.Candidates {
		row := d.rows[m]
		if isNew {
			row.New++
		}
		switch {
		case c.isLacking() && len(album.Reasons) == 0:
			row.Proposed[album.Era]++
		case !isNew:
		case c.here:
			row.NewHere++
		case strangers:
			row.NewByStrangers++
		case c.byUs:
			row.NewHeld++
		case ours:
			row.NewByDoubted++
		}
	}
	if isNew && strangers && len(album.Label.Candidates) > 0 {
		d.report.ByStrangers = append(d.report.ByStrangers, albums.StrangerAlbum{ReleaseGroupID: album.ReleaseGroupID, Title: album.Title, Type: album.Type,
			Date: album.Date, Credit: album.Credit, Labels: album.Label.Candidates})
	}
}

func dateOf(first mbtool.AlbumDate) albums.Date {
	out := albums.Date{Value: first.First.String(), Precision: first.First.Precision()}
	out.ReleaseDate, out.ReleaseYear = first.Stored()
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

func countPressings(all []*mbdump.Pressing, first mbtool.AlbumDate) albums.Pressings {
	out := albums.Pressings{Official: first.Official, OfficialUndated: first.Undated, Other: map[string]int{}, EarliestOther: first.Other.String()}
	for _, p := range all {
		if p.Status != mbdump.StatusOfficial {
			out.Other[cmp.Or(p.Status, "none")]++
		}
	}
	return out
}

func describeCounts(counts map[string]int) string {
	var out []string
	for _, name := range mbtool.SortedKeys(counts) {
		out = append(out, fmt.Sprintf("%d of status %s", counts[name], name))
	}
	return strings.Join(out, ", ")
}

// isActName reports whether a label's name is that of an artist of ours or of one
// credited on the album, as on a self-release.
func (d *decider) isActName(label string, credits []mbdump.CreditedArtist) bool {
	key := mbtool.NameKey(label)
	return d.artistNames[key] || slices.ContainsFunc(credits, func(c mbdump.CreditedArtist) bool {
		return key == mbtool.NameKey(c.Name) || key == mbtool.NameKey(c.CreditedAs)
	})
}

// whoIsOn reports whether the credit names somebody, which Various Artists is not,
// and whether one of them is ours, if only by the name.
func (d *decider) whoIsOn(credits []mbdump.CreditedArtist) (somebody, ours bool) {
	for _, c := range credits {
		if c.IsSpecialPurpose() {
			continue
		}
		somebody = true
		ours = ours || len(d.ids.Holders(c.MBID)) > 0 || len(d.ids.Named(c)) > 0
	}
	return somebody, ours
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
		if a := d.ids.Safe(c); a != nil {
			album.Artists = append(album.Artists, albums.Artist{OurArtist: *a, Role: role, Position: i, CreditedAs: c.CreditedAs,
				TheirID: c.MBID, TheirName: c.Name, Disambiguation: c.Disambiguation, NameDiffers: !a.IsNamed(c)})
			if d.blocked[credit{a.ArtistID, album.ReleaseGroupID}] {
				held[albums.ArtistBlocked] = fmt.Sprintf("it is excluded for artist %d, %s", a.ArtistID, a.Name)
			}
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
	names := []string{mbtool.LooseKey(album.Credit)}
	seen := map[*ourRelease]bool{}
	compare := func(releases []*ourRelease) {
		for _, release := range releases {
			if seen[release] {
				continue
			}
			seen[release] = true
			switch {
			case release.unmatched && nearTitle(title, release.words):
				album.PossibleMatches = append(album.PossibleMatches, release.Release)
			case !release.unmatched && sameTitle(title, release.words):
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
		names = append(names, mbtool.LooseKey(c.Name), mbtool.LooseKey(c.CreditedAs))
	}
	for _, name := range names {
		compare(d.byArtistName[name])
	}
	for _, release := range d.byNobody {
		if sameTitle(title, release.words) {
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
