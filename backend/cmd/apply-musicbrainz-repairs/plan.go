package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// change is everything one run does to one artist. A repair takes Releases and
// Members away, an undo puts them back.
type change struct {
	ArtistID uint   `json:"artist_id"`
	Name     string `json:"name"`
	// MBID is the wrong MusicBrainz id of the plan. A removal has none.
	MBID string `json:"mbid"`
	// Before and After have the columns that are written, whole fields at a time.
	Before values `json:"before"`
	After  values `json:"after"`
	// HeldBy names by field the other artists that had the value before too, so
	// that an undo can tell them from one that has it since.
	HeldBy   map[string][]uint `json:"held_by,omitempty"`
	Releases []releaseCopy     `json:"releases,omitempty"`
	Members  []memberLink      `json:"members,omitempty"`
}

func (c change) empty() bool {
	return len(c.After) == 0 && len(c.Releases) == 0 && len(c.Members) == 0
}

// fields lists the fields that the change writes.
func (c change) fields() []string {
	return slices.DeleteFunc(slices.Clone(allFields), func(field string) bool {
		_, written := c.After[columnsOf(field)[0]]
		return !written
	})
}

func (c *change) set(before, after values) {
	maps.Copy(c.Before, before)
	maps.Copy(c.After, after)
}

// of gives the columns of one field.
func (v values) of(field string) values {
	part := values{}
	for _, column := range columnsOf(field) {
		part[column] = v[column]
	}
	return part
}

// same reports whether both have the same values, the metro aside: a job works
// it out anew from the place.
func (v values) same(other values) bool {
	for column, value := range v {
		if column != "metro" && !equal(value, other[column]) {
			return false
		}
	}
	return true
}

// sameAsPlanned compares a stored value with one of the plan, which has null for an
// empty one, however that is stored.
func sameAsPlanned(stored, planned *string) bool {
	return equal(stored, planned) || planned == nil && trimmed(stored) == ""
}

func (v values) asPlanned(place values) bool {
	for column, planned := range place {
		if !sameAsPlanned(v[column], planned) {
			return false
		}
	}
	return true
}

func (v values) String() string {
	if _, isPlace := v["city"]; isPlace {
		place := mbtool.Place{City: shared.DerefOrEmpty(v["city"]), State: shared.DerefOrEmpty(v["state"]), Country: shared.DerefOrEmpty(v["country"])}
		text := show(utils.NilIfEmpty(place.String()))
		if v["metro"] != nil {
			text += fmt.Sprintf(" (metro %q)", *v["metro"])
		}
		return text
	}
	var parts []string
	for _, column := range mbtool.SortedKeys(v) {
		parts = append(parts, show(v[column]))
	}
	return strings.Join(parts, " ")
}

// show quotes a value, which also escapes characters that could rewrite or
// reorder the line.
func show(s *string) string {
	if s == nil {
		return "empty"
	}
	return fmt.Sprintf("%q", *s)
}

// The reasons for a skip, in the order they are printed.
const (
	skipGone       = "the artist no longer exists, so nothing of it is changed"
	skipRenamed    = "the artist has another name now, so nothing of it is changed"
	skipOtherID    = "the artist has another MusicBrainz id now, so nothing of it is repaired"
	skipNotJudged  = "it no longer has the value that the plan gives as the one before"
	skipEmptied    = "it is empty and the wrong id is gone already, so perhaps an earlier run filled it and a person emptied it since"
	skipInUse      = "another of our artists has the link"
	skipRetitled   = "the release has another title now"
	skipCredits    = "the release is credited to somebody else, or not to this artist"
	skipTouched    = "a person did something with the release"
	skipMatched    = "the artist has another MusicBrainz id since, so nothing of it is put back"
	skipChanged    = "it was changed since, and stays"
	skipHeld       = "another of our artists has the old value since"
	skipBack       = "it exists again"
	skipTaken      = "another release has its address, now or before, or its MusicBrainz id"
	skipNoNamed    = "it was deleted since, or is a tag that was merged into another, so the release comes back without it"
	skipNoRelease  = "it came from a release that does not come back, and no other release of the artist has it"
	skipNoColumn   = "the record has a value for a column that no longer exists"
	skipNoPartner  = "the other artist no longer exists"
	skipPlay       = "the play is gone, or was matched again since"
	skipDone       = "it is already as the plan wants it"
	skipDoneGone   = "the release no longer exists"
	skipDoneBefore = "it is already as it was before"
)

var skipReasons = []string{skipGone, skipRenamed, skipOtherID, skipNotJudged, skipEmptied, skipInUse, skipRetitled, skipCredits, skipTouched, skipMatched, skipChanged, skipHeld,
	skipBack, skipTaken, skipNoNamed, skipNoRelease, skipNoColumn, skipNoPartner, skipPlay, skipDone, skipDoneGone, skipDoneBefore}

// skip is a part of the source that is not written.
type skip struct {
	ArtistID uint
	Name     string
	What     string
	Reason   string
	Detail   string
}

// plan is everything a confirmed run writes, and what it leaves out.
type plan struct {
	Kind string
	// Source is the digest of the plan file and Clear the derived data to clear, so
	// that a plan reviewed with one cannot be written with another. An undo has
	// neither.
	Source  string
	Clear   []string
	Changes []change
	// Doubtful are the releases to delete that are on the Bandcamp page that their
	// artist keeps, so perhaps not the other act's.
	Doubtful []string
	Skips    []skip
}

func (p plan) PlanKind() string      { return p.Kind }
func (p plan) PlanChanges() []change { return p.Changes }

func (p plan) Digest(target string) (string, error) {
	return mbtool.DigestOf(fmt.Sprintf("%s%d-releases%d-skip%d", p.Kind, len(p.Changes), len(p.releaseIDs()), len(p.Skips)), target, p)
}

func (p plan) releaseIDs() []uint {
	var ids []uint
	for _, c := range p.Changes {
		ids = append(ids, c.releaseIDs()...)
	}
	return ids
}

// What --clear-derived can name.
const (
	clearPlayers = "players"
	clearMarks   = "marks"
	clearMembers = "members"
)

var clearable = []string{clearPlayers, clearMarks, clearMembers}

// planRepairs plans one change for each artist that has something left to repair.
func planRepairs(in input, clear []string, now stored) plan {
	p := plan{Kind: mbtool.KindRepair, Source: in.digest, Clear: clear}
	seen := map[string]bool{}
	for _, e := range in.entries {
		c, skips := planRepair(e, clear, now)
		// A link between two artists of the plan goes with the first.
		c.Members = slices.DeleteFunc(c.Members, func(m memberLink) bool {
			twice := seen[m.key()]
			seen[m.key()] = true
			return twice
		})
		p.Skips = append(p.Skips, skips...)
		p.Doubtful = append(p.Doubtful, now.doubtful(c)...)
		if !c.empty() {
			p.Changes = append(p.Changes, c)
		}
	}
	return p
}

func (s stored) doubtful(c change) []string {
	if len(c.Releases) == 0 {
		return nil
	}
	var found []string
	ours, known := c.pageAfter(s.byID[c.ArtistID])
	for _, r := range c.Releases {
		for _, link := range s.releases[r.ID].links {
			if page, ok := pageOf(link); known && ok && page == ours {
				found = append(found, fmt.Sprintf("artist %d %q: release %d %q, %q", c.ArtistID, c.Name, r.ID, r.Title, link))
				break
			}
		}
	}
	return found
}

func (m memberLink) key() string { return fmt.Sprintf("%d-%d-%s", m.Source, m.Target, m.Type) }

func planRepair(e entry, clear []string, now stored) (change, []skip) {
	c := change{ArtistID: e.ArtistID, Name: e.Name, MBID: e.MBID, Before: values{}, After: values{}}
	remember := func(field string, others []uint) {
		if len(others) > 0 {
			if c.HeldBy == nil {
				c.HeldBy = map[string][]uint{}
			}
			c.HeldBy[field] = others
		}
	}
	var skips []skip
	leave := func(what, reason, detail string) {
		skips = append(skips, skip{ArtistID: e.ArtistID, Name: e.Name, What: what, Reason: reason, Detail: detail})
	}
	if reason, detail := now.whyNotJudged(e); reason != "" {
		leave("everything", reason, detail)
		return c, skips
	}
	artist := now.byID[e.ArtistID]

	// A run empties the id, so with an empty one this can be a later run.
	repaired := artist.mbid() == ""
	if before := artist.columns(idField); before["musicbrainz_artist_id"] != nil {
		c.set(before, values{"musicbrainz_artist_id": nil})
		remember(idField, now.othersWithID(artist.mbid(), artist.ID))
	} else {
		leave(idField, skipDone, "")
	}

	for _, field := range fills.LinkFields {
		pair, listed := e.Links[field]
		if !listed {
			continue
		}
		stored, after := artist.all[field], pair[1]
		switch others := now.othersHolding(field, after, artist.ID); {
		case sameAsPlanned(stored, after):
			leave(field, skipDone, "")
		case !sameAsPlanned(stored, pair[0]):
			leave(field, skipNotJudged, show(stored))
		case repaired && pair[0] == nil:
			leave(field, skipEmptied, show(after))
		case len(others) > 0:
			leave(field, skipInUse, fmt.Sprintf("%s: artist %d", show(after), others[0]))
		default:
			c.set(values{field: stored}, values{field: after})
			remember(field, now.othersHolding(field, stored, artist.ID))
		}
	}

	place, before, after := artist.columns(placeField), values{}, values{}
	for i, column := range placeParts {
		before[column], after[column] = e.PlaceBefore[i], e.PlaceAfter[i]
	}
	switch {
	case before.same(after):
	case place.asPlanned(after):
		leave(placeField, skipDone, "")
	// City, state and country are judged together: a new state next to a city that
	// somebody else wrote would name a place that nobody meant.
	case !place.asPlanned(before):
		leave(placeField, skipNotJudged, place.String())
	case repaired && before.asPlanned(values{"city": nil, "state": nil, "country": nil}):
		leave(placeField, skipEmptied, after.String())
	default:
		after["metro"] = shared.DeriveMetro(geo.Default(), shared.Location{City: shared.DerefOrEmpty(after["city"]),
			State: shared.DerefOrEmpty(after["state"]), Country: shared.DerefOrEmpty(after["country"])})
		c.set(place, after)
	}

	for _, id := range e.Releases {
		what := fmt.Sprintf("release %d", id)
		r := now.releases[id]
		if r == nil {
			leave(what, skipDoneGone, "")
		} else if _, reason, detail := r.whyStays(e.ArtistID, false); reason != "" {
			leave(what, reason, detail)
		} else {
			c.Releases = append(c.Releases, r.releaseCopy)
		}
	}

	if slices.Contains(clear, clearMembers) {
		c.Members = slices.Clone(now.members[e.ArtistID])
	}
	if slices.Contains(clear, clearMarks) {
		if marks := artist.columns(marksField); !marks.same(noMarks) {
			c.set(marks, noMarks)
		}
	}
	if slices.Contains(clear, clearPlayers) && now.wrongPlayer(e, c, artist) != "" {
		url, ok := now.nextPlayers[e.ArtistID]
		// A release that the plan does not list can still be on the page it takes away.
		c.set(artist.columns(playerField), derivedPlayer(url, ok && !c.isOnRemovedPage(e, artist, url)))
	}
	return c, skips
}

// derivedPlayer is an album player that the catalog's rule gives, or none.
func derivedPlayer(url string, ok bool) values {
	if !ok {
		return values{"bandcamp_embed_url": nil, "bandcamp_embed_source": nil}
	}
	source := catalogm.BandcampEmbedSourceReleaseDerived
	return values{"bandcamp_embed_url": &url, "bandcamp_embed_source": &source}
}

// whyNotJudged says why the plan's judgement of an artist holds no longer. It
// rests on the wrong match, so where somebody has matched the artist anew, or made
// another act of it, no part of it holds.
func (s stored) whyNotJudged(e entry) (reason, detail string) {
	artist := s.byID[e.ArtistID]
	switch {
	case artist == nil:
		return skipGone, ""
	case artist.Name != e.Name:
		return skipRenamed, show(&artist.Name)
	case artist.mbid() != "" && artist.mbid() != e.MBID:
		return skipOtherID, show(artist.all["musicbrainz_artist_id"])
	}
	return "", ""
}

var noMarks = values{"discography_synced_at": nil, "links_enrich_attempted_at": nil}

func (c change) releaseIDs() []uint {
	var ids []uint
	for _, r := range c.Releases {
		ids = append(ids, r.ID)
	}
	return ids
}

// pageAfter gives the artist's Bandcamp page once the change is made.
func (c change) pageAfter(artist *storedArtist) (page mbtool.Account, ok bool) {
	link := artist.all["bandcamp"]
	if after, changes := c.After["bandcamp"]; changes {
		link = after
	}
	return pageOfStored("bandcamp", link)
}

// isOnRemovedPage reports whether a link leads to the Bandcamp page that the plan
// takes from the artist, and not to the one that the artist keeps.
func (c change) isOnRemovedPage(e entry, artist *storedArtist, link string) bool {
	pair, listed := e.Links["bandcamp"]
	page, ok := pageOf(link)
	if !listed || !ok {
		return false
	}
	theirs, known := pageOfStored("bandcamp", pair[0])
	ours, keeps := c.pageAfter(artist)
	return known && theirs == page && (!keeps || ours != page)
}

// wrongPlayer says how the stored data proves that the artist's album player is
// the other act's, or nothing. It holds after the repair too, when the releases
// and the link are gone. A player that a person chose, or that is on the page the
// artist keeps, is never wrong here.
func (s stored) wrongPlayer(e entry, c change, artist *storedArtist) string {
	player, source := trimmed(artist.all["bandcamp_embed_url"]), trimmed(artist.all["bandcamp_embed_source"])
	if player == "" || source != catalogm.BandcampEmbedSourceReleaseDerived && source != catalogm.BandcampEmbedSourceProfileResolved {
		return ""
	}
	page, onPage := pageOf(player)
	if ours, ok := c.pageAfter(artist); ok && onPage && ours == page {
		return ""
	}
	if source == catalogm.BandcampEmbedSourceReleaseDerived && len(e.Releases) > 0 {
		onOther := false
		for release, links := range s.releaseLinks[e.ArtistID] {
			onOther = onOther || !slices.Contains(e.Releases, release) && slices.Contains(links, player)
		}
		if !onOther {
			return "it came from a release, and from none that the plan leaves to the artist"
		}
	}
	if c.isOnRemovedPage(e, artist, player) {
		return "it is on the Bandcamp page that the plan takes away"
	}
	return ""
}

// planUndo plans to put back what a run took, where the artist still has exactly
// what the run left.
func planUndo(saved []change, now storedForUndo) plan {
	p := plan{Kind: mbtool.KindUndo}
	for _, c := range saved {
		leave := func(what, reason, detail string) {
			p.Skips = append(p.Skips, skip{ArtistID: c.ArtistID, Name: c.Name, What: what, Reason: reason, Detail: detail})
		}
		artist := now.byID[c.ArtistID]
		if artist == nil {
			leave("everything", skipGone, "")
			continue
		}
		// What a repair took belongs to the wrong match, not next to a new one. A
		// removal has nothing to do with the match.
		if id := artist.mbid(); id != "" && c.MBID != "" && id != c.MBID {
			leave("everything", skipMatched, show(&id))
			continue
		}
		back := change{ArtistID: c.ArtistID, Name: artist.Name, MBID: c.MBID, Before: values{}, After: values{}}
		// away has the releases that stay deleted.
		var away []releaseCopy
		for _, r := range c.Releases {
			what := fmt.Sprintf("release %d", r.ID)
			rows, gone, lost := now.fit(r.Rows)
			switch taken := now.taken[r.ID]; {
			case now.exists[r.ID]:
				leave(what, skipBack, "")
			case taken != 0:
				leave(what, skipTaken, fmt.Sprintf("%q: release %d", r.Title, taken))
				away = append(away, r)
			case lost != "":
				leave(what, skipNoColumn, fmt.Sprintf("%q: %s", r.Title, lost))
				away = append(away, r)
			default:
				for _, name := range gone {
					leave(fmt.Sprintf("%s on release %d", name, r.ID), skipNoNamed, "")
				}
				r.Rows = rows
				plays := []playLink{}
				for _, play := range r.Plays {
					if stored, found := now.freePlays[play.ID]; found && equal(stored, play.ArtistID) {
						plays = append(plays, play)
						continue
					}
					leave(fmt.Sprintf("the link of play %d to release %d", play.ID, r.ID), skipPlay, "")
				}
				r.Plays = plays
				back.Releases = append(back.Releases, r)
			}
		}
		for _, field := range c.fields() {
			stored, old := artist.columns(field), c.Before.of(field)
			var held []uint
			switch {
			case field == idField:
				held = now.othersWithID(mbdump.IDKey(trimmed(old["musicbrainz_artist_id"])), artist.ID)
			case slices.Contains(fills.LinkFields, field):
				held = now.othersHolding(field, old[field], artist.ID)
			}
			held = slices.DeleteFunc(held, func(id uint) bool { return slices.Contains(c.HeldBy[field], id) })
			switch {
			case stored.same(old):
				leave(field, skipDoneBefore, "")
			case !stored.same(c.After.of(field)):
				leave(field, skipChanged, stored.String())
			case len(held) > 0:
				leave(field, skipHeld, fmt.Sprintf("%s: artist %d", old, held[0]))
			// The page would play what the catalog does not have.
			case field == playerField && trimmed(old["bandcamp_embed_source"]) == catalogm.BandcampEmbedSourceReleaseDerived &&
				anyHasAddress(away, old["bandcamp_embed_url"]) && !anyHasAddress(back.Releases, old["bandcamp_embed_url"]) && !now.onRelease(artist.ID, old["bandcamp_embed_url"]):
				leave(field, skipNoRelease, old.String())
			default:
				back.set(stored, old)
			}
		}
		for _, m := range c.Members {
			what := fmt.Sprintf("the link %q of %d and %d", m.Type, m.Source, m.Target)
			rows, _, lost := now.fit(m.Rows)
			switch {
			case now.members[m.key()]:
				leave(what, skipBack, "")
			case now.byID[m.Source] == nil || now.byID[m.Target] == nil:
				leave(what, skipNoPartner, "")
			case lost != "":
				leave(what, skipNoColumn, lost)
			default:
				m.Rows = rows
				back.Members = append(back.Members, m)
			}
		}
		if !back.empty() {
			p.Changes = append(p.Changes, back)
		}
	}
	return p
}

// checkSaved refuses a record that this command cannot have written.
func checkSaved(r mbtool.Record[change]) error {
	if r.Kind != mbtool.KindRepair && r.Kind != mbtool.KindRemoval {
		return fmt.Errorf("it records %q, not a repair or a removal", r.Kind)
	}
	artists, releases := map[uint]bool{}, map[uint]bool{}
	for _, c := range r.Changes {
		if c.ArtistID == 0 || artists[c.ArtistID] || c.empty() {
			return fmt.Errorf("artist %d: it is there twice, or without a change", c.ArtistID)
		}
		if r.Kind == mbtool.KindRepair && !utils.IsValidMBID(c.MBID) {
			return fmt.Errorf("artist %d: it lacks the MusicBrainz id", c.ArtistID)
		}
		if r.Kind == mbtool.KindRemoval && (c.MBID != "" || len(c.Members) > 0 ||
			slices.ContainsFunc(c.fields(), func(field string) bool { return field != playerField && field != photoField })) {
			return fmt.Errorf("artist %d: it has something that no removal takes away", c.ArtistID)
		}
		artists[c.ArtistID] = true
		columns := 0
		for _, field := range c.fields() {
			for _, column := range columnsOf(field) {
				_, before := c.Before[column]
				if _, after := c.After[column]; !before || !after {
					return fmt.Errorf("artist %d, %s: it lacks the column %s", c.ArtistID, field, column)
				}
				columns++
			}
		}
		if len(c.Before) != columns || len(c.After) != columns {
			return fmt.Errorf("artist %d: it has a column that this command does not write", c.ArtistID)
		}
		for _, release := range c.Releases {
			if release.ID == 0 || releases[release.ID] {
				return fmt.Errorf("release %d is there twice", release.ID)
			}
			releases[release.ID] = true
			if err := release.check(c.ArtistID); err != nil {
				return fmt.Errorf("release %d: %w", release.ID, err)
			}
			if slices.ContainsFunc(release.Lifted, func(t trace) bool { return r.Kind != mbtool.KindRemoval || !slices.Contains(liftable, t.Kind) }) {
				return fmt.Errorf("release %d: it was held back, and no review lifts that", release.ID)
			}
		}
		for _, m := range c.Members {
			if err := m.check(c.ArtistID); err != nil {
				return fmt.Errorf("the link of artists %d and %d: %w", m.Source, m.Target, err)
			}
		}
	}
	return nil
}
