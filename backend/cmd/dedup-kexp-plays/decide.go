package main

import (
	"sort"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
)

// playCopy is one stored row of a KEXP play that is stored under more than one
// episode. Rows are grouped by (StationID, PlayID).
type playCopy struct {
	RowID             uint
	EpisodeID         uint
	StationID         uint
	PlayID            string
	AiredAt           *time.Time
	CreatedAt         time.Time
	ArtistID          *uint
	ReleaseID         *uint
	LabelID           *uint
	MatchState        string
	ReleaseLinkSource *string
	fillValues
	reportValues
}

// episodeInfo is what the plan needs to know about an episode holding a copy.
type episodeInfo struct {
	ID         uint
	ExternalID string
	StartsAt   *time.Time
	// PlaylistState is the episode's radio_episodes.playlist_state.
	PlaylistState string
	ShowName      string
	AirDate       string
	// RowsBefore counts every radio_plays row the episode holds, doubled or not.
	RowsBefore int
}

// episodeAnswer is KEXP's answer for one episode: the plays FetchPlaylist
// returns for its broadcast, which are the plays KEXP files under it plus
// unfiled plays that aired inside its window. The zero value is "no answer":
// a play is never decided on an episode whose fetch did not answer.
type episodeAnswer struct {
	Answered bool
	// NotFetchable is set when the episode has no numeric KEXP broadcast id,
	// so no request was made for it.
	NotFetchable bool
	PlayIDs      map[string]bool
}

// Rules that decide which copy stays. ruleFiling keeps the one holder whose
// KEXP answer returns the play (filed under its broadcast, or unfiled and
// aired inside its window).
const (
	ruleFiling   = "kexp_filing"
	ruleClock    = "clock"
	ruleTieBreak = "clock_lower_episode_id"
)

// Why KEXP's answers did not name exactly one holder, for plays the clock
// decides or cannot place. Every holder's fetch answered in each case.
// Several holders return a play when two holders are stored with the same
// KEXP broadcast id (they share one answer), when the play is filed under
// none of them and aired inside more than one of their windows, or when its
// air time cannot be read and more than one holder's request covers it.
const (
	causeSeveralHoldersReturned = "several_holders_returned_it"
	causeHolderAnsweredEmpty    = "no_holder_returned_it_a_holder_answered_empty"
	causeNoHolderReturned       = "no_holder_returned_it"
)

// linkColumns are the radio_plays link columns; two different non-empty
// values in one of them make a conflict.
var linkColumns = []string{"artist_id", "release_id", "label_id"}

// linkCompanionColumns are the columns that move with a link: match_state
// with artist_id, release_link_source with release_id.
var linkCompanionColumns = []string{"match_state", "release_link_source"}

// clockCauses lists the clock causes in the order the summary prints them.
var clockCauses = []string{causeSeveralHoldersReturned, causeHolderAnsweredEmpty, causeNoHolderReturned}

// Why a play is left alone without being a conflict, in the order the
// summary lists them.
const (
	undecidedTooRecent          = "a_holder_started_too_recently"
	undecidedHolderHasNoStart   = "a_holder_has_no_start"
	undecidedHolderFetchFailed  = "a_holders_fetch_failed"
	undecidedHolderNotFetchable = "a_holder_has_no_kexp_broadcast_id"
	undecidedAirTimesDisagree   = "copies_disagree_on_air_time"
	// undecidedClockCannotPlace covers a play with no air time and one that
	// no holder started at or before.
	undecidedClockCannotPlace = "clock_cannot_place_it"
)

var undecidedReasons = []string{
	undecidedTooRecent, undecidedHolderHasNoStart, undecidedHolderFetchFailed, undecidedHolderNotFetchable,
	undecidedAirTimesDisagree, undecidedClockCannotPlace,
}

// filingSettleTime is how long after a broadcast starts KEXP's filing of its plays is treated as final: no younger answer is cached, and no play with a younger holder is decided.
const filingSettleTime = 24 * time.Hour

// startedTooRecently reports whether the episode started less than
// filingSettleTime before now. An episode with no start is not judged here;
// leftAloneBeforeFetch leaves its plays alone on that ground.
func startedTooRecently(e episodeInfo, now time.Time) bool {
	return e.StartsAt != nil && now.Before(e.StartsAt.Add(filingSettleTime))
}

// beforeFetch is what stored data alone says about a play, before KEXP is
// asked: whether it is left alone whatever KEXP answers, and why.
type beforeFetch struct {
	Kind            string
	ConflictColumns []string
	UndecidedReason string
	// ConflictHolderTooRecent is set on a conflict one of whose holders also
	// started too recently.
	ConflictHolderTooRecent bool
}

// leftAlone reports whether the play is left alone whatever KEXP answers.
func (b beforeFetch) leftAlone() bool { return b.Kind != "" }

// leftAloneBeforeFetch applies, in order, the rules that need no KEXP answer:
// a conflict, a holder that started too recently, a holder with no start.
// The plan step fetches only the episodes of plays it does not leave alone,
// and decidePlay applies the same function first, so an episode never asked
// is never read as a failed fetch.
func leftAloneBeforeFetch(copies []playCopy, episodes map[uint]episodeInfo, now time.Time) beforeFetch {
	recent, noStart := false, false
	for _, c := range copies {
		e := episodes[c.EpisodeID]
		recent = recent || startedTooRecently(e, now)
		noStart = noStart || e.StartsAt == nil
	}
	switch cols := conflictColumns(copies); {
	case len(cols) > 0:
		return beforeFetch{Kind: kindConflict, ConflictColumns: cols, ConflictHolderTooRecent: recent}
	case recent:
		return beforeFetch{Kind: kindUndecided, UndecidedReason: undecidedTooRecent}
	case noStart:
		// The holder's age is unknown, so its filing cannot be shown to be
		// final.
		return beforeFetch{Kind: kindUndecided, UndecidedReason: undecidedHolderHasNoStart}
	}
	return beforeFetch{}
}

// Kinds of play decision.
const (
	kindDecided   = "decided"
	kindConflict  = "conflict"
	kindUndecided = "undecided"
)

// artistMove gives the kept row a removed copy's artist link with its
// match_state.
type artistMove struct {
	FromRowID  uint   `json:"from_row_id"`
	ArtistID   uint   `json:"artist_id"`
	MatchState string `json:"match_state"`
}

// releaseMove gives the kept row a removed copy's release link with its
// release_link_source.
type releaseMove struct {
	FromRowID uint `json:"from_row_id"`
	ReleaseID uint `json:"release_id"`
	// LinkSource is nil when the removed copy's source is NULL.
	LinkSource *string `json:"release_link_source"`
}

// labelMove gives the kept row a removed copy's label link.
type labelMove struct {
	FromRowID uint `json:"from_row_id"`
	LabelID   uint `json:"label_id"`
}

// adminSourceMove marks the kept row's release, which a removed copy also
// links with source 'admin', as admin-chosen.
type adminSourceMove struct {
	FromRowID uint `json:"from_row_id"`
	ReleaseID uint `json:"release_id"`
}

// fieldFill fills an empty fill column on the kept row from a removed copy.
type fieldFill struct {
	Column    string `json:"column"`
	Value     string `json:"value"`
	FromRowID uint   `json:"from_row_id"`
}

// keptRowUpdate is everything a play's kept row takes from its removed
// copies: their links and the fill values it lacks.
type keptRowUpdate struct {
	Artist      *artistMove      `json:"artist,omitempty"`
	Release     *releaseMove     `json:"release,omitempty"`
	Label       *labelMove       `json:"label,omitempty"`
	AdminSource *adminSourceMove `json:"admin_source,omitempty"`
	Fills       []fieldFill      `json:"fills,omitempty"`
}

func (m keptRowUpdate) empty() bool {
	return m.Artist == nil && m.Release == nil && m.Label == nil && m.AdminSource == nil && len(m.Fills) == 0
}

// playDecision is the outcome for one doubled play.
type playDecision struct {
	StationID uint
	PlayID    string
	Kind      string
	Copies    []playCopy

	// Decided plays.
	Rule          string
	Kept          playCopy
	Removed       []playCopy
	KeptRowUpdate keptRowUpdate
	Fields        fieldDifferences

	// ClockCause is set whenever filing did not name exactly one holder and
	// every holder answered.
	ClockCause string
	// ClockKeptRowID is the row the clock alone would keep, 0 when the clock
	// cannot place the play.
	ClockKeptRowID uint

	// Conflict plays: the link columns whose copies carry two different
	// non-empty values, and whether a holder also started too recently.
	ConflictColumns         []string
	ConflictHolderTooRecent bool
	// Undecided plays.
	UndecidedReason string

	// LinkCompanionsDiffer lists match_state and release_link_source when the
	// removed copies carrying a link the kept row takes disagree on it.
	LinkCompanionsDiffer []string

	// MBIDsDiffer is set when the copies do not all carry the same value in
	// some MusicBrainz id column (an empty value counts as a value).
	MBIDsDiffer bool
}

// decidePlay applies the keep rule to one play's copies as of now, the plan
// run's time. copies holds at least two rows, one per episode, all with the
// same station and play id. A decided play keeps exactly one of its copies and
// removes all the others.
func decidePlay(copies []playCopy, episodes map[uint]episodeInfo, answers map[uint]episodeAnswer, now time.Time) playDecision {
	sorted := append([]playCopy(nil), copies...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RowID < sorted[j].RowID })
	d := playDecision{
		StationID:   sorted[0].StationID,
		PlayID:      sorted[0].PlayID,
		Copies:      sorted,
		MBIDsDiffer: mbIDsDiffer(sorted),
	}
	if pre := leftAloneBeforeFetch(sorted, episodes, now); pre.leftAlone() {
		d.Kind = pre.Kind
		d.ConflictColumns = pre.ConflictColumns
		d.ConflictHolderTooRecent = pre.ConflictHolderTooRecent
		d.UndecidedReason = pre.UndecidedReason
		return d
	}
	clockRowID, clockTie, clockReason := clockPick(sorted, episodes)
	d.ClockKeptRowID = clockRowID

	if reason := missingAnswerReason(sorted, answers); reason != "" {
		d.Kind = kindUndecided
		d.UndecidedReason = reason
		return d
	}

	var claimants []playCopy
	anyEmpty := false
	for _, c := range sorted {
		a := answers[c.EpisodeID]
		if len(a.PlayIDs) == 0 {
			anyEmpty = true
		}
		if a.PlayIDs[c.PlayID] {
			claimants = append(claimants, c)
		}
	}

	if len(claimants) == 1 {
		d.Kind = kindDecided
		d.Rule = ruleFiling
		d.keep(claimants[0])
		return d
	}

	switch {
	case len(claimants) > 1:
		d.ClockCause = causeSeveralHoldersReturned
	case anyEmpty:
		d.ClockCause = causeHolderAnsweredEmpty
	default:
		d.ClockCause = causeNoHolderReturned
	}

	if clockRowID == 0 {
		d.Kind = kindUndecided
		d.UndecidedReason = clockReason
		return d
	}
	d.Kind = kindDecided
	d.Rule = ruleClock
	if clockTie {
		d.Rule = ruleTieBreak
	}
	for _, c := range sorted {
		if c.RowID == clockRowID {
			d.keep(c)
		}
	}
	return d
}

// keep records kept as the surviving copy, every other copy as removed, what
// the kept row takes from them, and how their other fields differ.
func (d *playDecision) keep(kept playCopy) {
	d.Kept = kept
	d.Removed = nil
	for _, c := range d.Copies {
		if c.RowID != kept.RowID {
			d.Removed = append(d.Removed, c)
		}
	}
	d.KeptRowUpdate = planKeptRowUpdate(kept, d.Removed)
	d.Fields = compareFields(kept, d.Removed)
	d.LinkCompanionsDiffer = linkCompanionsDiffer(d.KeptRowUpdate, d.Removed)
}

// linkCompanionsDiffer lists match_state when the kept row takes an artist
// that removed copies carry with different match states, and
// release_link_source when it takes a release they carry with different
// sources.
func linkCompanionsDiffer(m keptRowUpdate, removed []playCopy) []string {
	var cols []string
	if a := m.Artist; a != nil {
		states := map[string]bool{}
		for _, r := range removed {
			if uintIs(r.ArtistID, a.ArtistID) {
				states[r.MatchState] = true
			}
		}
		if len(states) > 1 {
			cols = append(cols, "match_state")
		}
	}
	if rel := m.Release; rel != nil {
		sources := map[string]bool{}
		for _, r := range removed {
			if uintIs(r.ReleaseID, rel.ReleaseID) {
				sources[shared.DerefOrEmpty(r.ReleaseLinkSource)] = true
			}
		}
		if len(sources) > 1 {
			cols = append(cols, "release_link_source")
		}
	}
	return cols
}

// missingAnswerReason returns why some holder has no answer, or "" when every
// holder's fetch answered. A failed fetch outranks a missing broadcast id.
func missingAnswerReason(copies []playCopy, answers map[uint]episodeAnswer) string {
	reason := ""
	for _, c := range copies {
		a := answers[c.EpisodeID]
		switch {
		case a.Answered:
		case a.NotFetchable:
			if reason == "" {
				reason = undecidedHolderNotFetchable
			}
		default:
			return undecidedHolderFetchFailed
		}
	}
	return reason
}

// clockPick returns the copy in the episode that started most recently at or
// before the play's air time, and whether two or more episodes share that
// start (then the lower episode id is picked). When the clock cannot place the
// play it returns 0 and the undecided reason: copies that disagree on the air
// time, a holder with no start (it cannot be ruled out; decidePlay leaves
// such plays alone before it calls clockPick, which stays correct on its
// own), or, for no air time or no holder starting at or before it,
// undecidedClockCannotPlace.
func clockPick(copies []playCopy, episodes map[uint]episodeInfo) (rowID uint, tie bool, reason string) {
	var aired *time.Time
	for _, c := range copies {
		if c.AiredAt == nil {
			continue
		}
		if aired != nil && !aired.Equal(*c.AiredAt) {
			return 0, false, undecidedAirTimesDisagree
		}
		aired = c.AiredAt
	}
	if aired == nil {
		return 0, false, undecidedClockCannotPlace
	}

	var best *playCopy
	var bestStart time.Time
	var bestEpisode uint
	for i := range copies {
		c := &copies[i]
		start := episodes[c.EpisodeID].StartsAt
		if start == nil {
			return 0, false, undecidedHolderHasNoStart
		}
		if start.After(*aired) {
			continue
		}
		switch {
		case best == nil || start.After(bestStart):
			best, bestStart, bestEpisode, tie = c, *start, c.EpisodeID, false
		case start.Equal(bestStart):
			tie = true
			if c.EpisodeID < bestEpisode {
				best, bestEpisode = c, c.EpisodeID
			}
		}
	}
	if best == nil {
		return 0, false, undecidedClockCannotPlace
	}
	return best.RowID, tie, ""
}

// conflictColumns lists the link columns (artist_id, release_id, label_id)
// whose copies carry two different non-empty values.
func conflictColumns(copies []playCopy) []string {
	var cols []string
	for _, col := range linkColumns {
		seen := map[uint]bool{}
		for _, c := range copies {
			if v := c.link(col); v != nil {
				seen[*v] = true
			}
		}
		if len(seen) > 1 {
			cols = append(cols, col)
		}
	}
	return cols
}

// link returns the copy's value in a link column, nil for an unknown column.
func (c playCopy) link(column string) *uint {
	switch column {
	case "artist_id":
		return c.ArtistID
	case "release_id":
		return c.ReleaseID
	case "label_id":
		return c.LabelID
	}
	return nil
}

// planKeptRowUpdate computes what the kept row takes from the removed copies.
// The copies carry no conflicting link (conflictColumns is empty), so each
// link column has at most one non-empty value across them. Removed copies are
// in row id order, and the first one carrying a link supplies it.
//
// Links move in groups, the way every writer of radio_plays sets them:
// artist_id with match_state, release_id with release_link_source, label_id
// alone. A group moves only when the kept row's link is empty. A fill column
// empty on the kept row is filled from the most recently created removed copy
// carrying a value (newerCopy), whether or not the copies agree; a non-empty
// one is never overwritten.
func planKeptRowUpdate(kept playCopy, removed []playCopy) keptRowUpdate {
	var m keptRowUpdate
	for _, r := range removed {
		if kept.ArtistID == nil && r.ArtistID != nil && m.Artist == nil {
			m.Artist = &artistMove{FromRowID: r.RowID, ArtistID: *r.ArtistID, MatchState: r.MatchState}
		}
		if kept.LabelID == nil && r.LabelID != nil && m.Label == nil {
			m.Label = &labelMove{FromRowID: r.RowID, LabelID: *r.LabelID}
		}
	}

	// A release link marked 'admin' on any copy is never replaced by the
	// matcher or the backfill; the kept row carries that mark forward.
	var releaseFrom, adminFrom *playCopy
	for i := range removed {
		r := &removed[i]
		if r.ReleaseID == nil {
			continue
		}
		if releaseFrom == nil {
			releaseFrom = r
		}
		if adminFrom == nil && isAdminSource(r.ReleaseLinkSource) {
			adminFrom = r
		}
	}
	switch {
	case kept.ReleaseID == nil && releaseFrom != nil:
		from := releaseFrom
		if adminFrom != nil {
			from = adminFrom
		}
		m.Release = &releaseMove{FromRowID: from.RowID, ReleaseID: *from.ReleaseID, LinkSource: from.ReleaseLinkSource}
	case kept.ReleaseID != nil && adminFrom != nil && !isAdminSource(kept.ReleaseLinkSource):
		m.AdminSource = &adminSourceMove{FromRowID: adminFrom.RowID, ReleaseID: *adminFrom.ReleaseID}
	}

	for _, col := range fillColumns {
		if !blank(kept.get(col)) {
			continue
		}
		var from *playCopy
		for i := range removed {
			r := &removed[i]
			if !blank(r.get(col)) && (from == nil || newerCopy(*r, *from)) {
				from = r
			}
		}
		if from != nil {
			m.Fills = append(m.Fills, fieldFill{Column: col, Value: *from.get(col), FromRowID: from.RowID})
		}
	}
	return m
}

// mbIDsDiffer reports whether the copies disagree in any MusicBrainz id
// column, an empty value counting as a value.
func mbIDsDiffer(copies []playCopy) bool {
	for _, col := range mbColumns {
		first := normalized(copies[0].get(col))
		for _, c := range copies[1:] {
			if normalized(c.get(col)) != first {
				return true
			}
		}
	}
	return false
}

func isAdminSource(s *string) bool {
	return s != nil && *s == catalogm.RadioPlayReleaseLinkSourceAdmin
}
