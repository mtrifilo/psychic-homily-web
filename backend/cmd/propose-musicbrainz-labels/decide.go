package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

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

// decider compares the labels of our releases with the download and collects the
// report.
type decider struct {
	ours             ours
	theirs           *mbdump.AlbumCredits
	pressings        *mbdump.AlbumPressings
	ids              *mbtool.ArtistIDs
	excludedReleases map[uint][]string
	// blocked are the credits that a file of excluded albums forbids.
	blocked map[credit]bool

	report *albumlabels.Report
}

func newDecider(r *albumlabels.Report, from ours, theirs *mbdump.AlbumCredits, pressings *mbdump.AlbumPressings, excluded exclusions) *decider {
	d := &decider{ours: from, theirs: theirs, pressings: pressings, excludedReleases: excluded.releases, blocked: map[credit]bool{}, report: r}
	r.Labels, r.Mapping, r.ToConfirm = []albumlabels.Label{}, []albumlabels.Mapping{}, []albumlabels.Mapping{}
	r.Proposed, r.Reissues, r.Unclear, r.Held = []albumlabels.Missing{}, []albumlabels.Missing{}, []albumlabels.Missing{}, []albumlabels.Missing{}
	r.Unsupported = []albumlabels.Unsupported{}
	var excludedArtists map[uint][]string
	excludedArtists, r.ExcludedGone = excluded.artists.ForArtists(from.artists)
	d.ids = mbtool.NewArtistIDs(from.artists, theirs.Artists, excludedArtists)
	var excludedAlbums mbtool.AlbumExclusions
	excludedAlbums, r.ExcludedAlbumsGone = excluded.albums.ForArtists(from.artists)
	unknown := map[string]bool{}
	for _, e := range excludedAlbums {
		if their := theirs.Albums[e.ReleaseGroupID]; their != nil {
			d.blocked[credit{e.ArtistID, their.MBID}] = true
		} else {
			unknown[e.ReleaseGroupID] = true
		}
	}
	r.Counts.ExcludedAlbumsUnknown = len(unknown)
	gone := maps.Clone(excluded.releases)
	for _, release := range from.releases {
		delete(gone, release.ReleaseID)
	}
	r.ExcludedReleasesGone = append([]uint{}, mbtool.SortedKeys(gone)...)
	return d
}

// counting are the pressings that say that an album is on a label.
func counting(pressings []*mbdump.Pressing) []*mbdump.Pressing {
	return slices.DeleteFunc(slices.Clone(pressings), func(p *mbdump.Pressing) bool {
		return p.Status != mbdump.StatusOfficial && p.Status != mbdump.StatusPromotion
	})
}

// labelsOn gives the names of the labels on pressings, by id.
func labelsOn(pressings []*mbdump.Pressing) map[string]string {
	names := map[string]string{}
	for _, p := range pressings {
		for _, l := range p.Labels {
			if l.MBID != "" {
				names[l.MBID] = l.Name
			}
		}
	}
	return names
}

// labelNames are the names of the labels on pressings, each once and in order.
func labelNames(pressings []*mbdump.Pressing) []string {
	return append([]string{}, slices.Compact(slices.Sorted(maps.Values(labelsOn(pressings))))...)
}

// weigh fills in the evidence of the candidates and decides on the labels of
// ours. onLabels are the release groups with a pressing on a candidate. A release
// that is held back is no evidence: its id can be that of another act's album.
func (d *decider) weigh(candidates map[uint][]*albumlabels.Candidate, onLabels []string, confirmed albumlabels.Confirmed) error {
	inDownload := map[string]int{}
	for _, group := range onLabels {
		all, err := d.pressings.OfReleaseGroup(group)
		if err != nil {
			return err
		}
		for id := range labelsOn(counting(all)) {
			inDownload[id]++
		}
	}
	releasesOn := map[string][]*ourRelease{}
	stored := map[uint]int{}
	for _, release := range d.ours.releases {
		their := d.theirs.Albums[release.ReleaseGroupID]
		if their == nil {
			continue
		}
		if reasons, _ := d.holdRelease(release, their); len(reasons) > 0 {
			continue
		}
		for label := range release.stored {
			if release.hasIndependently(label) {
				stored[label]++
			}
		}
		all, err := d.pressings.OfReleaseGroup(release.ReleaseGroupID)
		if err != nil {
			return err
		}
		for id := range labelsOn(counting(all)) {
			releasesOn[id] = append(releasesOn[id], release)
		}
	}
	for _, l := range d.ours.labels {
		roster, rosterOn, err := d.weighRoster(l.LabelID)
		if err != nil {
			return err
		}
		of := candidates[l.LabelID]
		for _, c := range of {
			c.Roster, c.Albums, c.AlbumsHere = rosterOn[c.MBID], inDownload[c.MBID], len(releasesOn[c.MBID])
			for _, release := range releasesOn[c.MBID] {
				if release.hasIndependently(l.LabelID) {
					c.AlbumsAgree++
				}
			}
		}
		slices.SortFunc(of, stronger)
		label := albumlabels.Label{OurLabel: l.OurLabel, Place: l.Place.String(), Founded: l.Founded, Roster: roster, Stored: stored[l.LabelID], Candidates: []albumlabels.Candidate{}}
		seen := map[*ourRelease]bool{}
		for _, c := range of {
			for _, release := range releasesOn[c.MBID] {
				if !seen[release] {
					seen[release] = true
					c.AlbumsOnlyHere++
				}
			}
			label.Candidates = append(label.Candidates, *c)
		}
		label.Decision, label.Theirs = choose(l, of, roster+stored[l.LabelID], confirmed)
		d.report.Labels = append(d.report.Labels, label)
	}
	undecideShared(d.report.Labels)
	for _, l := range d.report.Labels {
		entry := albumlabels.Mapping{LabelID: l.LabelID, Name: l.Name, IDs: l.Theirs}
		switch {
		case l.Decision == albumlabels.FromFile:
			d.report.Mapping = append(d.report.Mapping, entry)
		case len(l.Theirs) > 0:
			d.report.ToConfirm = append(d.report.ToConfirm, entry)
		}
	}
	return nil
}

// weighRoster counts the artists on the roster of a label of ours whose id is safe,
// and by MusicBrainz label those of them with a pressing on it. An album that is
// excluded for the artist does not count. Every album on a candidate was asked for
// by its current id, which is the one that d.blocked has.
func (d *decider) weighRoster(label uint) (safe int, on map[string]int, err error) {
	on = map[string]int{}
	for _, a := range d.ours.roster[label] {
		if len(d.ids.Doubts(a)) > 0 {
			continue
		}
		safe++
		pressings, err := d.pressings.OfArtist(a.MBID)
		if err != nil {
			return 0, nil, err
		}
		pressings = slices.DeleteFunc(counting(pressings), func(p *mbdump.Pressing) bool {
			return slices.ContainsFunc(p.ReleaseGroups, func(group string) bool { return d.blocked[credit{a.ArtistID, group}] })
		})
		for id := range labelsOn(pressings) {
			on[id]++
		}
	}
	return safe, on, nil
}

// decide compares every release of ours with the labels that weigh decided on.
func (d *decider) decide() error {
	r := d.report
	for _, release := range d.ours.releases {
		r.Counts.Releases++
		their := d.theirs.Albums[release.ReleaseGroupID]
		if their == nil {
			if release.ReleaseGroupID == "" {
				r.Counts.WithoutID++
			} else {
				r.Counts.UnknownID++
			}
			for i := range r.Labels {
				if release.stored[r.Labels[i].LabelID] != nil {
					r.Labels[i].Counts.Today++
					r.Labels[i].Counts.Unchecked++
				}
			}
			continue
		}
		all, err := d.pressings.OfReleaseGroup(release.ReleaseGroupID)
		if err != nil {
			return err
		}
		d.decideRelease(release, their, all)
	}
	for _, list := range []*[]albumlabels.Missing{&r.Proposed, &r.Reissues, &r.Unclear, &r.Held} {
		slices.SortFunc(*list, byLabelThenNewest)
	}
	slices.SortFunc(r.Unsupported, func(a, b albumlabels.Unsupported) int {
		return cmp.Or(cmp.Compare(a.Label.LabelID, b.Label.LabelID), cmp.Compare(a.ReleaseID, b.ReleaseID))
	})
	return nil
}

func byLabelThenNewest(a, b albumlabels.Missing) int {
	return cmp.Or(cmp.Compare(a.Label.LabelID, b.Label.LabelID), cmp.Compare(yearOf(b), yearOf(a)), cmp.Compare(a.ReleaseID, b.ReleaseID))
}

func yearOf(m albumlabels.Missing) int {
	if m.Year == nil {
		return 0
	}
	return *m.Year
}

// decideRelease compares one release with all pressings of its album.
func (d *decider) decideRelease(release *ourRelease, their *mbdump.AlbumCredit, all []*mbdump.Pressing) {
	r := d.report
	counted := counting(all)
	on, onAny := labelsOn(counted), labelsOn(all)
	reasons, why := d.holdRelease(release, their)
	isOn := func(l albumlabels.Label, labels map[string]string) bool {
		return slices.ContainsFunc(l.Theirs, func(id string) bool { _, ok := labels[id]; return ok })
	}
	var also []albumlabels.OurLabel
	for _, l := range r.Labels {
		if isOn(l, on) || release.stored[l.LabelID] != nil {
			also = append(also, l.OurLabel)
		}
	}
	for i := range r.Labels {
		l := &r.Labels[i]
		if sources := release.stored[l.LabelID]; sources != nil {
			l.Counts.Today++
			switch {
			case len(l.Theirs) == 0 || len(reasons) > 0:
				l.Counts.Unchecked++
			case isOn(*l, on):
				l.Counts.Supported++
			default:
				l.Counts.Unsupported++
				unsupported := albumlabels.Unsupported{Release: release.Release, Label: l.OurLabel, Sources: sources, Theirs: labelNames(counted)}
				for _, c := range l.Candidates {
					if _, ok := on[c.MBID]; ok {
						unsupported.OtherCandidates = append(unsupported.OtherCandidates, c.MBID)
					}
				}
				r.Unsupported = append(r.Unsupported, unsupported)
			}
			continue
		}
		if !isOn(*l, on) {
			if isOn(*l, onAny) {
				r.Counts.OtherStatus++
			}
			continue
		}
		missing := albumlabels.Missing{Release: release.Release, Label: l.OurLabel, Decision: l.Decision, Year: release.year, Reasons: reasons, Why: why,
			AlsoOn: slices.DeleteFunc(slices.Clone(also), func(o albumlabels.OurLabel) bool { return o.LabelID == l.LabelID })}
		missing.Position, missing.Evidence = readPressings(counted, l.Theirs)
		missing.Evidence.ReleaseGroupID, missing.Evidence.Title, missing.Evidence.Credit = their.MBID, their.Title, mbdump.CreditText(their.Credits)
		missing.Evidence.TitleDiffers = mbtool.NameKey(release.Title) != mbtool.NameKey(their.Title)
		if missing.Year == nil {
			if year := earliestOf(counted).Year; year != 0 {
				missing.Year = &year
			}
		}
		switch {
		case len(missing.Reasons) > 0:
			r.Held = append(r.Held, missing)
		case missing.Position == albumlabels.First:
			r.Proposed = append(r.Proposed, missing)
		case missing.Position == albumlabels.Later:
			r.Reissues = append(r.Reissues, missing)
		default:
			r.Unclear = append(r.Unclear, missing)
		}
	}
}

// earliestOf gives the earliest date of the pressings, or none when none has one.
func earliestOf(pressings []*mbdump.Pressing) (earliest mbdump.Date) {
	for _, p := range pressings {
		if p.Date.Before(earliest) {
			earliest = p.Date
		}
	}
	return earliest
}

// readPressings says when our label, which is each of ids, first put the album out.
// At least one of pressings, which all count, is on it.
func readPressings(pressings []*mbdump.Pressing, ids []string) (albumlabels.Position, albumlabels.Evidence) {
	earliest := earliestOf(pressings)
	var first *mbdump.Pressing
	on := map[string]bool{}
	catalogNumber := ""
	var dates, others []mbdump.Date
	e := albumlabels.Evidence{Pressings: len(pressings)}
	for _, p := range pressings {
		found := false
		number := ""
		for _, l := range p.Labels {
			if slices.Contains(ids, l.MBID) {
				found, on[l.MBID] = true, true
				if number == "" && !mbtool.IsLabelPlaceholder(l.CatalogNumber) {
					number = l.CatalogNumber
				}
			}
		}
		if !found {
			others = append(others, p.Date)
			if p.Date.Year == 0 {
				e.UndatedOthers++
			}
			continue
		}
		e.OnLabel++
		dates = append(dates, p.Date)
		if first == nil || p.Date.Before(first.Date) || p.Date == first.Date && p.MBID < first.MBID {
			first, catalogNumber = p, number
		}
	}
	e.Labels, e.Earliest, e.OnLabelFrom = mbtool.SortedKeys(on), earliest.String(), first.Date.String()
	e.PressingID, e.CatalogNumber = first.MBID, catalogNumber
	e.EarliestLabels = labelNames(slices.DeleteFunc(slices.Clone(pressings), func(p *mbdump.Pressing) bool { return p.Date != earliest }))
	switch {
	case e.OnLabel == e.Pressings:
		return albumlabels.First, e
	case earliest.Year == 0:
		return albumlabels.Unclear, e
	case first.Date == earliest:
		if slices.ContainsFunc(others, func(date mbdump.Date) bool {
			return date.Year != 0 && date.Precision() != mbdump.FullDate && couldBe(date, earliest)
		}) {
			return albumlabels.Unclear, e
		}
		return albumlabels.First, e
	case len(e.EarliestLabels) == 0:
		return albumlabels.Unclear, e
	case slices.ContainsFunc(dates, func(date mbdump.Date) bool { return couldBe(date, earliest) }):
		return albumlabels.Unclear, e
	}
	return albumlabels.Later, e
}

// couldBe reports whether two dates can be one day, as far as both are known. No
// date can be any.
func couldBe(a, b mbdump.Date) bool {
	for _, part := range [][2]int{{a.Year, b.Year}, {a.Month, b.Month}, {a.Day, b.Day}} {
		if part[0] == 0 || part[1] == 0 {
			return true
		}
		if part[0] != part[1] {
			return false
		}
	}
	return true
}

// holdRelease says what about the album or its artists here holds its labels back,
// in the order of albumlabels.Reasons.
func (d *decider) holdRelease(release *ourRelease, their *mbdump.AlbumCredit) (reasons []albumlabels.Reason, why []string) {
	hold := func(reason albumlabels.Reason, text string) {
		reasons, why = append(reasons, reason), append(why, text)
	}
	if excluded, ok := d.excludedReleases[release.ReleaseID]; ok {
		hold(albumlabels.ReleaseExcluded, "the release is excluded: "+strings.Join(excluded, "; "))
	}
	var blocked, excluded, unsafe, notCredited []string
	safe, credited := false, false
	for _, a := range release.artists {
		who := fmt.Sprintf("artist %d, %s", a.ArtistID, a.Name)
		if d.blocked[credit{a.ArtistID, their.MBID}] {
			blocked = append(blocked, who)
		}
		doubts := d.ids.Doubts(a)
		if doubt, ok := doubts[mbtool.Excluded]; ok {
			excluded = append(excluded, doubt)
		}
		if len(doubts) > 0 {
			for _, doubt := range mbtool.SortedKeys(doubts) {
				unsafe = append(unsafe, who+": "+string(doubt))
			}
			continue
		}
		safe = true
		if slices.ContainsFunc(their.Credits, func(c mbdump.CreditedArtist) bool { return d.ids.Safe(c) == a }) {
			credited = true
		} else {
			notCredited = append(notCredited, who)
		}
	}
	if len(blocked) > 0 {
		hold(albumlabels.AlbumExcluded, "the album is excluded for "+strings.Join(blocked, " and "))
	}
	if len(excluded) > 0 {
		hold(albumlabels.ArtistExcluded, strings.Join(excluded, "; "))
	}
	switch {
	case len(release.artists) == 0:
		hold(albumlabels.NoSafeArtist, "the album has no artist here")
	case !safe:
		hold(albumlabels.NoSafeArtist, strings.Join(unsafe, "; "))
	case !credited:
		hold(albumlabels.NotCredited, fmt.Sprintf("MusicBrainz credits %s, and not %s", mbdump.CreditText(their.Credits), strings.Join(notCredited, " and ")))
	}
	return reasons, why
}
