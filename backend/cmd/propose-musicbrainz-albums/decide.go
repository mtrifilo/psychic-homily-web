package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// typeOf is what we call the MusicBrainz primary types that are imported.
var typeOf = map[string]catalogm.ReleaseType{"Album": catalogm.ReleaseTypeLP, "EP": catalogm.ReleaseTypeEP}

type exclusions struct {
	artists  mbtool.Exclusions
	releases map[uint][]string
	albums   mbtool.AlbumExclusions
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
	// byNobody are the releases without an artist and without a current id.
	byNobody []*ourRelease
	// artistNames has the mbtool.NameKey of every artist of ours.
	artistNames map[string]bool
	matches     map[string][]albums.LabelMatch
	rows        map[albums.LabelMatch]*albums.LabelRow

	report *albums.Report
}

func newDecider(r *albums.Report, from ours, labels *ourLabels, found *mbdump.FoundAlbums, theirs *mbdump.AlbumCredits, excluded exclusions) *decider {
	d := &decider{ours: from, excluded: excluded,
		place: map[uint]int{}, had: map[string]*ourRelease{}, blocked: map[credit]bool{}, byArtist: map[uint][]*ourRelease{}, byArtistName: map[string][]*ourRelease{},
		artistNames: map[string]bool{}, matches: labels.match(found.Labels), rows: map[albums.LabelMatch]*albums.LabelRow{}, report: r}
	r.Proposed, r.Held, r.ByStrangers, r.Labels, r.LabelsUnmatched = []albums.Album{}, []albums.Album{}, []albums.StrangerAlbum{}, []albums.LabelRow{}, []albums.OurLabel{}
	var excludedArtists map[uint][]string
	excludedArtists, r.ExcludedGone = excluded.artists.ForArtists(from.artists)
	d.ids = mbtool.NewArtistIDs(from.artists, theirs.Artists, excludedArtists)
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
			release.current = their.MBID
			if had := d.had[their.MBID]; had == nil || d.isExcluded(had) {
				d.had[their.MBID] = release
			}
		} else {
			if len(release.artists) == 0 {
				d.byNobody = append(d.byNobody, release)
			}
		}
		names := map[string]bool{}
		release.Artists = []string{}
		for _, a := range release.artists {
			release.Artists = append(release.Artists, a.Name)
			d.byArtist[a.ArtistID] = append(d.byArtist[a.ArtistID], release)
			names[mbtool.LooseKey(a.Name)] = true
		}
		for name := range names {
			d.byArtistName[name] = append(d.byArtistName[name], release)
		}
	}
	var excludedAlbums mbtool.AlbumExclusions
	excludedAlbums, r.ExcludedAlbumsGone = excluded.albums.ForArtists(from.artists)
	unknownAlbums := map[string]bool{}
	for _, e := range excludedAlbums {
		if their := theirs.Albums[e.ReleaseGroupID]; their != nil {
			d.blocked[credit{e.ArtistID, their.MBID}] = true
		} else {
			unknownAlbums[e.ReleaseGroupID] = true
		}
	}
	c.ExcludedAlbumsUnknown = len(unknownAlbums)
	r.ExcludedReleasesGone = append([]uint{}, slices.Sorted(maps.Keys(releasesGone))...)
	d.labelRows(found.Labels)
	return d
}

func (d *decider) isExcluded(release *ourRelease) bool {
	return len(d.excluded.releases[release.ReleaseID]) > 0
}

func (d *decider) labelRows(theirs []mbdump.Label) {
	matched := map[uint]bool{}
	for _, l := range theirs {
		for _, m := range d.matches[l.MBID] {
			matched[m.LabelID] = true
			d.rows[m] = &albums.LabelRow{LabelMatch: m, Type: l.Type, Disambiguation: l.Disambiguation, Proposed: map[albums.Era]int{}}
		}
	}
	for _, l := range d.ours.labels {
		if !matched[l.LabelID] {
			d.report.LabelsUnmatched = append(d.report.LabelsUnmatched, l)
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
	var lacking []*judged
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
		album := &judged{candidate: c, held: held{}, Album: albums.Album{ReleaseGroupID: c.MBID, Title: c.Title, Type: string(c.kind), Era: d.eraOf(date), Date: date,
			DateDoubt: first.MayBeOlder(), Credit: mbdump.CreditText(c.Credits), Pressings: countPressings(all, first),
			Label: labelOf(real, d.matches, func(name string) bool { return d.isActName(name, c.Credits) })}}
		if c.isLacking() {
			d.judge(album, first)
			lacking = append(lacking, album)
		} else {
			d.countOnLabels(album)
		}
	}
	compareListed(lacking)
	for _, album := range lacking {
		if err := album.giveReasons(); err != nil {
			return err
		}
		if len(album.Reasons) > 0 {
			r.Held = append(r.Held, album.Album)
		} else {
			r.Proposed = append(r.Proposed, album.Album)
		}
		d.countOnLabels(album)
	}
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

// held gathers what holds an album back, in words.
type held map[albums.Reason][]string

func (h held) add(reason albums.Reason, format string, args ...any) {
	h[reason] = append(h[reason], fmt.Sprintf(format, args...))
}

// judged is an album of the report while it is put together.
type judged struct {
	candidate candidate
	albums.Album
	held held
}

// giveReasons writes what holds the album back into it, in the order of
// albums.Reasons. One missing there would turn a held album into a proposal.
func (a *judged) giveReasons() error {
	for _, reason := range albums.Reasons {
		if why := a.held[reason]; len(why) > 0 {
			a.Reasons, a.Why = append(a.Reasons, reason), append(a.Why, strings.Join(why, "; "))
		}
	}
	if len(a.Reasons) != len(a.held) {
		return fmt.Errorf("album %s is held back for a reason that albums.Reasons lacks: %v", a.ReleaseGroupID, a.held)
	}
	return nil
}

// judge fills in what depends on our side, for an album we lack: who of ours it
// credits, whether it is announceable, and what holds it back.
func (d *decider) judge(album *judged, first mbtool.AlbumDate) {
	album.Announceable, album.NotAnnounceable = catalogm.ReleaseAnnounceable(
		&catalogm.Release{ReleaseDate: album.Date.ReleaseDate, ReleaseYear: album.Date.ReleaseYear}, d.report.GeneratedAt)
	d.readCredit(album)
	if had := album.candidate.had; had != nil {
		album.held.add(albums.OnExcludedRelease, "release %d, %s, has its id and is excluded: %s", had.ReleaseID, had.Title, strings.Join(d.excluded.releases[had.ReleaseID], "; "))
	}
	if album.Pressings.Official == 0 {
		album.held.add(albums.NoOfficialPressing, "its pressings are %s", describeCounts(album.Pressings.Other))
	}
	if first.IsAfterOther() || album.DateDoubt != "" && album.Era == albums.New {
		album.held.add(albums.UncertainDate, "%s", album.DateDoubt)
	}
	d.compareTitles(album)
}

// countOnLabels counts an album in the rows of the labels like ours that it is on,
// and lists a new one by artists we lack.
func (d *decider) countOnLabels(album *judged) {
	c := album.candidate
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
		default:
			row.NewByNobody++
		}
	}
	if isNew && strangers && len(album.Label.Candidates) > 0 {
		d.report.ByStrangers = append(d.report.ByStrangers, albums.StrangerAlbum{ReleaseGroupID: album.ReleaseGroupID, Title: album.Title, Type: album.Type,
			Date: album.Date, Credit: album.Credit, Labels: album.Label.Candidates, DateDoubt: album.DateDoubt})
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

// readCredit fills in who is credited, and what about them holds the album back.
func (d *decider) readCredit(album *judged) {
	credits := album.candidate.Credits
	reading := mbtool.ReadCredit(credits)
	roles := reading.Roles
	if roles == nil {
		album.HeldWord = reading.HeldWord
		if roles = reading.RolesIfConfirmed; roles != nil {
			album.held.add(albums.UnconfirmedWord, "the joining word %q is not in the rule, and is read here as joining equals", reading.HeldWord)
		} else {
			album.held.add(albums.UnclearWord, "the joining word %q is not in the rule", reading.HeldWord)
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
				TheirID: c.MBID, TheirName: c.Name, Disambiguation: c.Disambiguation, NameDiffers: mbtool.NameKey(a.Name) != mbtool.NameKey(c.Name)})
			if d.blocked[credit{a.ArtistID, album.ReleaseGroupID}] {
				album.held.add(albums.ArtistBlocked, "it is excluded for artist %d, %s", a.ArtistID, a.Name)
			}
			onlyGuests = onlyGuests && role == string(catalogm.ArtistReleaseRoleFeatured)
			if why := d.ids.OtherWithName(a, c); why != "" {
				album.held.add(albums.OtherHasName, "%s", why)
			}
			continue
		}
		doubted := d.ids.Holders(c.MBID)
		if len(doubted) == 0 {
			doubted = d.ids.Named(c)
		}
		for _, a := range doubted {
			doubts := d.ids.Doubts(a)
			for _, doubt := range slices.Sorted(maps.Keys(doubts)) {
				album.held.add(albums.Reason(doubt), "the credit names %s; artist %d, %s: %s", c.CreditedAs, a.ArtistID, a.Name, doubts[doubt])
			}
			album.InDoubt = append(album.InDoubt, albums.Doubted{ArtistID: a.ArtistID, Name: a.Name, CreditedAs: c.CreditedAs, Role: role, Position: i,
				Doubts: slices.Sorted(maps.Keys(doubts))})
			onlyGuests = onlyGuests && role == string(catalogm.ArtistReleaseRoleFeatured)
		}
		if len(doubted) == 0 {
			album.NotOurs = append(album.NotOurs, albums.Stranger{MBID: c.MBID, Name: c.Name, CreditedAs: c.CreditedAs, Role: role, Position: i, Disambiguation: c.Disambiguation})
		}
	}
	if onlyGuests {
		album.held.add(albums.OnlyFeatured, "every artist of ours on it is a guest")
	}
}

// compareTitles looks through our releases by the credited artists, by a second
// entry of ours with the name of one or of the whole credit, and by nobody.
func (d *decider) compareTitles(album *judged) {
	title := titleWords(album.Title)
	names := []string{album.Credit}
	seen := map[*ourRelease]bool{}
	// act are the words of the name under which the releases are looked up.
	compare := func(releases []*ourRelease, act []string) {
		for _, release := range releases {
			if seen[release] || release.current == album.ReleaseGroupID {
				continue
			}
			switch {
			case release.current == "" && (nearTitle(title, release.words) || nearTitle(ofAct(title, act), ofAct(release.words, act))):
				album.PossibleMatches = append(album.PossibleMatches, release.Release)
			case release.current != "" && shareTitle(album.Title, release.Title):
				album.SameTitle = append(album.SameTitle, release.Release)
			default:
				continue
			}
			seen[release] = true
		}
	}
	for _, c := range album.candidate.Credits {
		if c.IsSpecialPurpose() {
			continue
		}
		for _, a := range d.ids.Holders(c.MBID) {
			compare(d.byArtist[a.ArtistID], titleWords(a.Name))
			names = append(names, a.Name)
		}
		names = append(names, c.Name, c.CreditedAs)
	}
	for _, name := range names {
		compare(d.byArtistName[mbtool.LooseKey(name)], titleWords(name))
	}
	for _, release := range d.byNobody {
		if sameTitle(title, release.words) {
			album.PossibleMatches = append(album.PossibleMatches, release.Release)
		}
	}
	byID := func(a, b albums.Release) int { return cmp.Compare(a.ReleaseID, b.ReleaseID) }
	slices.SortFunc(album.PossibleMatches, byID)
	slices.SortFunc(album.SameTitle, byID)
	for _, r := range album.PossibleMatches {
		if r.ReleaseGroupID == "" {
			album.held.add(albums.PossibleMatch, "%s has no MusicBrainz id to compare", describe(r))
		} else {
			album.held.add(albums.PossibleMatch, "%s has the id %s, which the download lacks", describe(r), r.ReleaseGroupID)
		}
	}
	for _, r := range album.SameTitle {
		if wholeTitle(r.Title) == wholeTitle(album.Title) && r.Type == album.Type {
			album.held.add(albums.SameAlbumHere, "%s has the id %s", describe(r), r.ReleaseGroupID)
		}
	}
}

func describe(r albums.Release) string {
	by := "nobody"
	if len(r.Artists) > 0 {
		by = strings.Join(r.Artists, " and ")
	}
	return fmt.Sprintf("release %d, %s by %s, of %s,", r.ReleaseID, r.Title, by, yearOf(r.Year))
}

func yearOf(year *int) string {
	if year == nil {
		return "an unknown year"
	}
	return strconv.Itoa(*year)
}

// compareListed notes which albums of the report have one title and artist, and
// holds back those that also have one type.
func compareListed(list []*judged) {
	type work struct {
		artist uint
		title  string
	}
	of := map[work][]*judged{}
	for _, album := range list {
		for _, title := range titleKeys(album.Title) {
			for _, a := range album.Artists {
				of[work{a.ArtistID, title}] = append(of[work{a.ArtistID, title}], album)
			}
		}
	}
	for _, same := range of {
		for _, a := range same {
			for _, b := range same {
				if a == b || slices.Contains(a.SameTitleListed, b.ReleaseGroupID) {
					continue
				}
				a.SameTitleListed = append(a.SameTitleListed, b.ReleaseGroupID)
				if wholeTitle(a.Title) == wholeTitle(b.Title) && a.Type == b.Type {
					a.held.add(albums.SameAlbumListed, "%s, %s, of %s is in this report too", b.ReleaseGroupID, b.Title, yearOf(b.Date.ReleaseYear))
				}
			}
		}
	}
	for _, album := range list {
		slices.Sort(album.SameTitleListed)
		slices.Sort(album.held[albums.SameAlbumListed])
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
