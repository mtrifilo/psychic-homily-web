package main

import (
	"sort"
	"strings"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// playCopy is one stored row of a KEXP play that is stored under more than one
// episode. Rows are grouped by (StationID, PlayID).
type playCopy struct {
	RowID             uint
	EpisodeID         uint
	StationID         uint
	PlayID            string
	AiredAt           *time.Time
	ArtistID          *uint
	ReleaseID         *uint
	LabelID           *uint
	MatchState        string
	ReleaseLinkSource *string
	MBRecordingID     *string
	MBArtistID        *string
	MBReleaseID       *string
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

// episodeAnswer is KEXP's answer for one episode. The zero value is "no
// answer": a play is never decided on an episode whose fetch did not answer.
type episodeAnswer struct {
	Answered bool
	// NotFetchable is set when the episode has no numeric KEXP broadcast id,
	// so no request was made for it.
	NotFetchable bool
	PlayIDs      map[string]bool
}

// Rules that decide which copy stays.
const (
	ruleFiling   = "kexp_filing"
	ruleClock    = "clock"
	ruleTieBreak = "clock_lower_episode_id"
)

// Why KEXP's filing did not name exactly one holder, for plays the clock
// decides or cannot place. Every holder's fetch answered in each case.
const (
	causeSeveralHoldersReturned = "several_holders_returned_it"
	causeHolderAnsweredEmpty    = "no_holder_returned_it_a_holder_answered_empty"
	causeNoHolderReturned       = "no_holder_returned_it"
)

// Why a play is left alone without being a conflict.
const (
	undecidedHolderFetchFailed  = "a_holders_fetch_failed"
	undecidedHolderNotFetchable = "a_holder_has_no_kexp_broadcast_id"
	undecidedClockCannotPlace   = "clock_cannot_place_it"
)

// Kinds of play decision.
const (
	kindDecided   = "decided"
	kindConflict  = "conflict"
	kindUndecided = "undecided"
)

// MusicBrainz id columns a kept row can have filled. The names are the SQL
// column names; the apply step accepts only these.
const (
	mbColumnRecording = "musicbrainz_recording_id"
	mbColumnArtist    = "musicbrainz_artist_id"
	mbColumnRelease   = "musicbrainz_release_id"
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

// mbFill fills an empty MusicBrainz id on the kept row from a removed copy.
type mbFill struct {
	Column    string `json:"column"`
	Value     string `json:"value"`
	FromRowID uint   `json:"from_row_id"`
}

// matchMove is everything a play's kept row takes from its removed copies.
type matchMove struct {
	Artist      *artistMove      `json:"artist,omitempty"`
	Release     *releaseMove     `json:"release,omitempty"`
	Label       *labelMove       `json:"label,omitempty"`
	AdminSource *adminSourceMove `json:"admin_source,omitempty"`
	MBFills     []mbFill         `json:"musicbrainz_fills,omitempty"`
}

func (m matchMove) empty() bool {
	return m.Artist == nil && m.Release == nil && m.Label == nil && m.AdminSource == nil && len(m.MBFills) == 0
}

// playDecision is the outcome for one doubled play.
type playDecision struct {
	StationID uint
	PlayID    string
	Kind      string
	Copies    []playCopy

	// Decided plays.
	Rule      string
	Kept      playCopy
	Removed   []playCopy
	MatchMove matchMove

	// ClockCause is set whenever filing did not name exactly one holder and
	// every holder answered.
	ClockCause string
	// ClockKeptRowID is the row the clock alone would keep, 0 when the clock
	// cannot place the play.
	ClockKeptRowID uint

	// Conflict plays: the link columns whose copies carry two different
	// non-empty values.
	ConflictColumns []string
	// Undecided plays.
	UndecidedReason string

	// MBIDsDiffer is set when the copies do not all carry the same value in
	// some MusicBrainz id column (an empty value counts as a value).
	MBIDsDiffer bool
}

// decidePlay applies the keep rule to one play's copies. copies holds at least
// two rows, one per episode, all with the same station and play id. A decided
// play keeps exactly one of its copies and removes all the others.
func decidePlay(copies []playCopy, episodes map[uint]episodeInfo, answers map[uint]episodeAnswer) playDecision {
	sorted := append([]playCopy(nil), copies...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RowID < sorted[j].RowID })
	d := playDecision{
		StationID:   sorted[0].StationID,
		PlayID:      sorted[0].PlayID,
		Copies:      sorted,
		MBIDsDiffer: mbIDsDiffer(sorted),
	}
	d.ClockKeptRowID, _ = clockPick(sorted, episodes)

	if cols := conflictColumns(sorted); len(cols) > 0 {
		d.Kind = kindConflict
		d.ConflictColumns = cols
		return d
	}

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

	keptRowID, tie := clockPick(sorted, episodes)
	if keptRowID == 0 {
		d.Kind = kindUndecided
		d.UndecidedReason = undecidedClockCannotPlace
		return d
	}
	d.Kind = kindDecided
	d.Rule = ruleClock
	if tie {
		d.Rule = ruleTieBreak
	}
	for _, c := range sorted {
		if c.RowID == keptRowID {
			d.keep(c)
		}
	}
	return d
}

// keep records kept as the surviving copy, every other copy as removed, and
// the match the kept row takes from them.
func (d *playDecision) keep(kept playCopy) {
	d.Kept = kept
	d.Removed = nil
	for _, c := range d.Copies {
		if c.RowID != kept.RowID {
			d.Removed = append(d.Removed, c)
		}
	}
	d.MatchMove = planMatchMove(kept, d.Removed)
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
// start (then the lower episode id is picked). It returns 0 when the clock
// cannot place the play: no air time, copies that disagree on the air time, a
// holder with no start (it cannot be ruled out), or no holder with a start at
// or before it.
func clockPick(copies []playCopy, episodes map[uint]episodeInfo) (rowID uint, tie bool) {
	var aired *time.Time
	for _, c := range copies {
		if c.AiredAt == nil {
			continue
		}
		if aired != nil && !aired.Equal(*c.AiredAt) {
			return 0, false
		}
		aired = c.AiredAt
	}
	if aired == nil {
		return 0, false
	}

	var best *playCopy
	var bestStart time.Time
	var bestEpisode uint
	for i := range copies {
		c := &copies[i]
		start := episodes[c.EpisodeID].StartsAt
		if start == nil {
			return 0, false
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
		return 0, false
	}
	return best.RowID, tie
}

// conflictColumns lists the link columns (artist_id, release_id, label_id)
// whose copies carry two different non-empty values.
func conflictColumns(copies []playCopy) []string {
	var cols []string
	for _, col := range []struct {
		name string
		get  func(playCopy) *uint
	}{
		{"artist_id", func(c playCopy) *uint { return c.ArtistID }},
		{"release_id", func(c playCopy) *uint { return c.ReleaseID }},
		{"label_id", func(c playCopy) *uint { return c.LabelID }},
	} {
		seen := map[uint]bool{}
		for _, c := range copies {
			if v := col.get(c); v != nil {
				seen[*v] = true
			}
		}
		if len(seen) > 1 {
			cols = append(cols, col.name)
		}
	}
	return cols
}

// planMatchMove computes what the kept row takes from the removed copies. The
// copies carry no conflicting link (conflictColumns is empty), so each link
// column has at most one non-empty value across them. Removed copies are in
// row id order, and the first one carrying a value supplies it.
//
// Columns move in groups, the way every writer of radio_plays sets them:
// artist_id with match_state, release_id with release_link_source, label_id
// alone. A group moves only when the kept row's link is empty. The
// MusicBrainz ids are KEXP's own data on each row, not match data: an empty one
// on the kept row is filled, a non-empty one is never overwritten.
func planMatchMove(kept playCopy, removed []playCopy) matchMove {
	var m matchMove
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

	for _, col := range []string{mbColumnRecording, mbColumnArtist, mbColumnRelease} {
		if !blank(mbValue(kept, col)) {
			continue
		}
		for _, r := range removed {
			if v := mbValue(r, col); !blank(v) {
				m.MBFills = append(m.MBFills, mbFill{Column: col, Value: *v, FromRowID: r.RowID})
				break
			}
		}
	}
	return m
}

// mbIDsDiffer reports whether the copies disagree in any MusicBrainz id
// column, an empty value counting as a value.
func mbIDsDiffer(copies []playCopy) bool {
	for _, col := range []string{mbColumnRecording, mbColumnArtist, mbColumnRelease} {
		first := normalizedMB(mbValue(copies[0], col))
		for _, c := range copies[1:] {
			if normalizedMB(mbValue(c, col)) != first {
				return true
			}
		}
	}
	return false
}

func mbValue(c playCopy, column string) *string {
	switch column {
	case mbColumnRecording:
		return c.MBRecordingID
	case mbColumnArtist:
		return c.MBArtistID
	case mbColumnRelease:
		return c.MBReleaseID
	}
	return nil
}

func normalizedMB(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

func blank(v *string) bool { return normalizedMB(v) == "" }

func isAdminSource(s *string) bool {
	return s != nil && *s == catalogm.RadioPlayReleaseLinkSourceAdmin
}
