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
	ids              *mbtool.ArtistIDs
	excludedArtists  map[uint][]string
	excludedReleases map[uint][]string
	// blocked are the credits that a file of excluded albums forbids.
	blocked map[credit]bool
	// pressingsOf gives all pressings of a release group.
	pressingsOf func(releaseGroup string) ([]*mbdump.Pressing, error)

	report *albumlabels.Report
}

func newDecider(r *albumlabels.Report, from ours, theirs *mbdump.AlbumCredits, excluded exclusions) *decider {
	d := &decider{ours: from, theirs: theirs, excludedReleases: excluded.releases, blocked: map[credit]bool{}, report: r}
	r.Labels, r.Mapping = []albumlabels.Label{}, []albumlabels.Mapping{}
	r.Proposed, r.Reissues, r.Unclear, r.Held = []albumlabels.Missing{}, []albumlabels.Missing{}, []albumlabels.Missing{}, []albumlabels.Missing{}
	r.Unsupported = []albumlabels.Unsupported{}
	d.excludedArtists, r.ExcludedGone = excluded.artists.ForArtists(from.artists)
	d.ids = mbtool.NewArtistIDs(from.artists, theirs.Artists, d.excludedArtists)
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
	r.ExcludedReleasesGone = append([]uint{}, sortedKeys(gone)...)
	return d
}

func sortedKeys[V any](m map[uint]V) []uint { return slices.Sorted(maps.Keys(m)) }

// counts reports whether a pressing says that an album is on a label.
func counts(p *mbdump.Pressing) bool {
	return p.Status == mbdump.StatusOfficial || p.Status == mbdump.StatusPromotion
}

// counted are the pressings of a release group that count, and all of them.
func (d *decider) counted(releaseGroup string) (counted, all []*mbdump.Pressing, err error) {
	if all, err = d.pressingsOf(releaseGroup); err != nil {
		return nil, nil, err
	}
	return slices.DeleteFunc(slices.Clone(all), func(p *mbdump.Pressing) bool { return !counts(p) }), all, nil
}

// labelIDs are the ids of the labels on pressings, each once.
func labelIDs(pressings []*mbdump.Pressing) map[string]bool {
	ids := map[string]bool{}
	for _, p := range pressings {
		for _, l := range p.Labels {
			if l.MBID != "" {
				ids[l.MBID] = true
			}
		}
	}
	return ids
}

// weigh fills in the evidence of the candidates and decides on the labels of
// ours. onLabels are the release groups with a pressing on a candidate, and byArtist
// gives the pressings that credit an artist, by MusicBrainz id.
func (d *decider) weigh(candidates map[uint][]*albumlabels.Candidate, onLabels []string, byArtist func(mbid string) ([]*mbdump.Pressing, error), confirmed mapping) error {
	inDownload := map[string]int{}
	for _, group := range onLabels {
		counted, _, err := d.counted(group)
		if err != nil {
			return err
		}
		for id := range labelIDs(counted) {
			inDownload[id]++
		}
	}
	releasesOn := map[string][]*ourRelease{}
	for _, release := range d.ours.releases {
		if d.theirs.Albums[release.ReleaseGroupID] == nil {
			continue
		}
		counted, _, err := d.counted(release.ReleaseGroupID)
		if err != nil {
			return err
		}
		for id := range labelIDs(counted) {
			releasesOn[id] = append(releasesOn[id], release)
		}
	}
	for _, l := range d.ours.labels {
		label := albumlabels.Label{OurLabel: l.OurLabel, Place: l.place(), Founded: l.Founded, Candidates: []albumlabels.Candidate{}}
		rosterOn := map[string]int{}
		for _, a := range d.ours.roster[l.LabelID] {
			if len(d.ids.Doubts(a)) > 0 {
				continue
			}
			label.Roster++
			pressings, err := byArtist(a.MBID)
			if err != nil {
				return err
			}
			for id := range labelIDs(slices.DeleteFunc(slices.Clone(pressings), func(p *mbdump.Pressing) bool { return !counts(p) })) {
				rosterOn[id]++
			}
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
		label.Decision, label.Theirs = choose(l, of, label.Roster, confirmed)
		d.report.Labels = append(d.report.Labels, label)
	}
	undecideShared(d.report.Labels)
	for _, l := range d.report.Labels {
		if len(l.Theirs) > 0 || l.Decision == albumlabels.FromFile {
			d.report.Mapping = append(d.report.Mapping, albumlabels.Mapping{LabelID: l.LabelID, Name: l.Name, IDs: l.Theirs})
		}
	}
	return nil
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
		counted, all, err := d.counted(release.ReleaseGroupID)
		if err != nil {
			return err
		}
		if err := d.decideRelease(release, their, counted, all); err != nil {
			return err
		}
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

func (d *decider) decideRelease(release *ourRelease, their *mbdump.AlbumCredit, counted, all []*mbdump.Pressing) error {
	r := d.report
	on, onAny := labelIDs(counted), labelIDs(all)
	isOn := func(l albumlabels.Label, ids map[string]bool) bool {
		return slices.ContainsFunc(l.Theirs, func(id string) bool { return ids[id] })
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
			case len(l.Theirs) == 0:
				l.Counts.Unchecked++
			case isOn(*l, on):
				l.Counts.Supported++
			default:
				l.Counts.Unsupported++
				r.Unsupported = append(r.Unsupported, albumlabels.Unsupported{Release: release.Release, Label: l.OurLabel, Sources: sources, Theirs: labelNames(counted)})
			}
			continue
		}
		if !isOn(*l, on) {
			if isOn(*l, onAny) {
				r.Counts.OtherStatus++
			}
			continue
		}
		missing := albumlabels.Missing{Release: release.Release, Label: l.OurLabel, Decision: l.Decision, Year: release.year,
			AlsoOn: slices.DeleteFunc(slices.Clone(also), func(o albumlabels.OurLabel) bool { return o.LabelID == l.LabelID })}
		missing.Position, missing.Evidence = readPressings(counted, l.Theirs)
		missing.Evidence.ReleaseGroupID, missing.Evidence.Title, missing.Evidence.Credit = their.MBID, their.Title, mbdump.CreditText(their.Credits)
		missing.Evidence.TitleDiffers = mbtool.NameKey(release.Title) != mbtool.NameKey(their.Title)
		if year := mbtool.ReadAlbumDate(all).First.Year; missing.Year == nil && year != 0 {
			missing.Year = &year
		}
		why := d.holdRelease(release, their)
		for _, reason := range albumlabels.Reasons {
			if text, ok := why[reason]; ok {
				missing.Reasons, missing.Why = append(missing.Reasons, reason), append(missing.Why, text)
			}
		}
		if len(missing.Reasons) != len(why) {
			return fmt.Errorf("release %d is held back for a reason that albumlabels.Reasons lacks: %v", release.ReleaseID, why)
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
	return nil
}

// labelNames are the names of the labels on pressings, each once and in order.
func labelNames(pressings []*mbdump.Pressing) []string {
	names := map[string]bool{}
	for _, p := range pressings {
		for _, l := range p.Labels {
			if l.MBID != "" {
				names[l.Name] = true
			}
		}
	}
	return append([]string{}, mbtool.SortedKeys(names)...)
}

// readPressings says when our label, which is each of ids, first put the album out.
// At least one of pressings, which all count, is on it.
func readPressings(pressings []*mbdump.Pressing, ids []string) (albumlabels.Position, albumlabels.Evidence) {
	var earliest mbdump.Date
	var first *mbdump.Pressing
	on := map[string]bool{}
	catalogNumber := ""
	var dates []mbdump.Date
	e := albumlabels.Evidence{Pressings: len(pressings)}
	for _, p := range pressings {
		if p.Date.Before(earliest) {
			earliest = p.Date
		}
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

// holdRelease says what about the album or its artists here holds its labels back.
func (d *decider) holdRelease(release *ourRelease, their *mbdump.AlbumCredit) map[albumlabels.Reason]string {
	why := map[albumlabels.Reason]string{}
	if reasons, ok := d.excludedReleases[release.ReleaseID]; ok {
		why[albumlabels.ReleaseExcluded] = "the release is excluded: " + strings.Join(reasons, "; ")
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
			unsafe = append(unsafe, who+": "+strings.Join(doubtNames(doubts), ", "))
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
		why[albumlabels.AlbumExcluded] = "the album is excluded for " + strings.Join(blocked, " and ")
	}
	if len(excluded) > 0 {
		why[albumlabels.ArtistExcluded] = strings.Join(excluded, "; ")
	}
	switch {
	case !safe && len(release.artists) == 0:
		why[albumlabels.NoSafeArtist] = "the album has no artist here"
	case !safe:
		why[albumlabels.NoSafeArtist] = strings.Join(unsafe, "; ")
	case !credited:
		why[albumlabels.NotCredited] = fmt.Sprintf("MusicBrainz credits %s, and not %s", mbdump.CreditText(their.Credits), strings.Join(notCredited, " and "))
	}
	return why
}

func doubtNames(doubts map[mbtool.IDDoubt]string) []string {
	var out []string
	for _, doubt := range slices.Sorted(maps.Keys(doubts)) {
		out = append(out, string(doubt))
	}
	return out
}
