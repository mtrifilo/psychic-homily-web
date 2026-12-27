package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
)

const (
	planCommand       = "dedup-kexp-plays"
	planFormatVersion = 1
)

// rowRef names one radio_plays row and the episode it was stored under.
type rowRef struct {
	RowID     uint `json:"row_id"`
	EpisodeID uint `json:"episode_id"`
}

// plannedPlay is one decided play: the row kept, the rows removed, and what
// the kept row takes from them.
type plannedPlay struct {
	StationID      uint           `json:"station_id"`
	ProviderPlayID string         `json:"provider_play_id"`
	Rule           string         `json:"rule"`
	ClockCause     string         `json:"clock_cause,omitempty"`
	ClockKeptRowID uint           `json:"clock_kept_row_id,omitempty"`
	Kept           rowRef         `json:"kept"`
	Removed        []rowRef       `json:"removed"`
	KeptRowUpdate  *keptRowUpdate `json:"kept_row_update,omitempty"`
}

type conflictRow struct {
	RowID     uint  `json:"row_id"`
	EpisodeID uint  `json:"episode_id"`
	ArtistID  *uint `json:"artist_id"`
	ReleaseID *uint `json:"release_id"`
	LabelID   *uint `json:"label_id"`
}

type conflictEntry struct {
	StationID      uint          `json:"station_id"`
	ProviderPlayID string        `json:"provider_play_id"`
	Columns        []string      `json:"columns"`
	Rows           []conflictRow `json:"rows"`
}

type undecidedEntry struct {
	StationID      uint     `json:"station_id"`
	ProviderPlayID string   `json:"provider_play_id"`
	Reason         string   `json:"reason"`
	ClockCause     string   `json:"clock_cause,omitempty"`
	Rows           []rowRef `json:"rows"`
}

type emptyEpisode struct {
	EpisodeID   uint       `json:"episode_id"`
	ExternalID  string     `json:"external_id"`
	ShowName    string     `json:"show_name"`
	AirDate     string     `json:"air_date"`
	StartsAt    *time.Time `json:"starts_at"`
	PlaysBefore int        `json:"plays_before"`
}

// moveCounts counts what kept rows take from removed copies.
type moveCounts struct {
	PlaysWithMove    int `json:"plays_with_a_kept_row_update"`
	Artist           int `json:"artist_links_moved"`
	Release          int `json:"release_links_moved"`
	Label            int `json:"label_links_moved"`
	AdminSource      int `json:"kept_releases_marked_admin"`
	KeptRowsWithFill int `json:"kept_rows_with_a_value_filled"`
	// KeptRowsWithMBIDFill counts kept rows with at least one MusicBrainz id
	// filled.
	KeptRowsWithMBIDFill int `json:"kept_rows_with_a_musicbrainz_id_filled"`
	// Fills counts filled values by fill column.
	Fills map[string]int `json:"values_filled_by_column"`
}

func (c *moveCounts) add(o moveCounts) {
	c.PlaysWithMove += o.PlaysWithMove
	c.Artist += o.Artist
	c.Release += o.Release
	c.Label += o.Label
	c.AdminSource += o.AdminSource
	c.KeptRowsWithFill += o.KeptRowsWithFill
	c.KeptRowsWithMBIDFill += o.KeptRowsWithMBIDFill
	for col, n := range o.Fills {
		if c.Fills == nil {
			c.Fills = map[string]int{}
		}
		c.Fills[col] += n
	}
}

// planSummary is what the plan step prints and records.
type planSummary struct {
	RowsInScope   int `json:"rows_in_scope"`
	DistinctPlays int `json:"distinct_plays"`
	RowsToRemove  int `json:"rows_to_remove"`
	RowsKept      int `json:"rows_kept"`
	RowsLeftAlone int `json:"rows_left_alone"`

	PlaysByFiling   int `json:"plays_decided_by_kexp_filing"`
	PlaysByClock    int `json:"plays_decided_by_clock"`
	PlaysByTieBreak int `json:"plays_decided_by_lower_episode_id"`
	// ClockCauses counts, for plays the clock decided, why KEXP's answers did
	// not; UndecidedClockCauses counts the same for plays the clock could not
	// place.
	ClockCauses          map[string]int `json:"clock_causes"`
	UndecidedClockCauses map[string]int `json:"clock_causes_of_undecided_plays"`
	// FilingClockDisagree counts filing-decided plays where the clock alone
	// would keep another row.
	FilingClockDisagree int `json:"plays_where_filing_and_clock_disagree"`

	Moves                moveCounts `json:"kept_row_updates"`
	PlaysWithMBIDsDiffer int        `json:"plays_whose_copies_differ_in_a_musicbrainz_id"`
	// The three counts below cover decided plays, by column; none of these
	// differences stops a removal.
	// FilledFromNewest counts plays whose kept row is empty in a fill column
	// while the removed copies carry different values; the newest supplies it.
	FilledFromNewest map[string]int `json:"plays_filled_from_the_newest_of_disagreeing_copies"`
	// KeptValueStays counts plays whose kept row and a removed copy carry
	// different non-empty values in a fill column; the kept row's stays.
	KeptValueStays map[string]int `json:"plays_where_the_kept_value_stays_over_a_different_one"`
	// ReportOnlyDiffer counts plays whose copies differ in a column nothing
	// moves (artist_name and the flags).
	ReportOnlyDiffer map[string]int `json:"plays_whose_copies_differ_report_only"`
	// LinkCompanionsDiffer counts plays whose kept row takes a link that the
	// removed copies carry with different match_state or release_link_source.
	LinkCompanionsDiffer map[string]int `json:"plays_whose_moved_link_companions_differ"`

	Conflicts         int            `json:"conflicts_left_alone"`
	ConflictsByColumn map[string]int `json:"conflicts_by_column"`
	// ConflictsWithRecentHolder counts conflicts one of whose holders also
	// started too recently.
	ConflictsWithRecentHolder int            `json:"conflicts_with_a_holder_started_too_recently"`
	Undecided                 int            `json:"undecided_left_alone"`
	UndecidedByReason         map[string]int `json:"undecided_by_reason"`

	EpisodesLosingPlays int            `json:"episodes_losing_plays"`
	EpisodesLeftEmpty   []emptyEpisode `json:"episodes_left_with_no_plays"`
	// RowsRefetchMayRestore counts rows to remove whose episode is not
	// 'complete' and whose own KEXP answer lists the play: the import only
	// inserts what a fetch returns, so a later fetch of that episode stores
	// the play under it again. A 'complete' episode that cmd/refetch-kexp-playlists
	// lists is fetched again too; its rows are not counted here.
	RowsRefetchMayRestore int `json:"rows_a_later_fetch_may_store_again"`

	Fetch fetchStats `json:"kexp"`
	// KEXPHTTPRequests, KEXPHTTPNotFound and KEXPHTTPFailures count HTTP
	// requests to KEXP when the command counts them at the transport. A 404 is
	// counted on its own: on a broadcast detail it is an empty answer, on a
	// plays page the fetch fails (counted in Fetch.Failed).
	KEXPHTTPRequests int `json:"kexp_http_requests"`
	KEXPHTTPNotFound int `json:"kexp_http_requests_not_found"`
	KEXPHTTPFailures int `json:"kexp_http_requests_failed"`
}

// planFile is the plan step's output and the apply step's only input.
type planFile struct {
	Command       string    `json:"command"`
	FormatVersion int       `json:"format_version"`
	GeneratedAt   time.Time `json:"generated_at"`
	Database      string    `json:"database"`
	// KEXPSource names the API whose answers decided the plan: realKEXPSource
	// or a fake API's base URL. Apply refuses a plan from a fake API.
	KEXPSource string           `json:"kexp_source"`
	Summary    planSummary      `json:"summary"`
	Plays      []plannedPlay    `json:"plays"`
	Conflicts  []conflictEntry  `json:"conflicts"`
	Undecided  []undecidedEntry `json:"undecided"`
}

// episodesToFetch lists, in id order, the episodes holding a copy of a play
// that leftAloneBeforeFetch does not leave alone as of now.
func episodesToFetch(snap *snapshot, now time.Time) []uint {
	seen := map[uint]bool{}
	var ids []uint
	for _, copies := range snap.Plays {
		if leftAloneBeforeFetch(copies, snap.Episodes, now).leftAlone() {
			continue
		}
		for _, c := range copies {
			if !seen[c.EpisodeID] {
				seen[c.EpisodeID] = true
				ids = append(ids, c.EpisodeID)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// buildPlan decides every doubled play as of now, the plan run's time, on the
// answers from kexpSource, and assembles the plan.
func buildPlan(snap *snapshot, answers map[uint]episodeAnswer, stats fetchStats, database, kexpSource string, now time.Time) planFile {
	plan := planFile{
		Command: planCommand, FormatVersion: planFormatVersion, GeneratedAt: now, Database: database, KEXPSource: kexpSource,
		Plays: []plannedPlay{}, Conflicts: []conflictEntry{}, Undecided: []undecidedEntry{},
	}
	s := &plan.Summary
	s.ClockCauses = map[string]int{}
	s.UndecidedClockCauses = map[string]int{}
	s.LinkCompanionsDiffer = map[string]int{}
	s.ConflictsByColumn = map[string]int{}
	s.UndecidedByReason = map[string]int{}
	s.Moves.Fills = map[string]int{}
	s.FilledFromNewest = map[string]int{}
	s.KeptValueStays = map[string]int{}
	s.ReportOnlyDiffer = map[string]int{}
	s.EpisodesLeftEmpty = []emptyEpisode{}
	s.Fetch = stats
	removedPerEpisode := map[uint]int{}

	for _, copies := range snap.Plays {
		d := decidePlay(copies, snap.Episodes, answers, now)
		s.DistinctPlays++
		s.RowsInScope += len(d.Copies)
		if d.MBIDsDiffer {
			s.PlaysWithMBIDsDiffer++
		}
		switch d.Kind {
		case kindConflict:
			s.Conflicts++
			s.RowsLeftAlone += len(d.Copies)
			for _, col := range d.ConflictColumns {
				s.ConflictsByColumn[col]++
			}
			if d.ConflictHolderTooRecent {
				s.ConflictsWithRecentHolder++
			}
			entry := conflictEntry{StationID: d.StationID, ProviderPlayID: d.PlayID, Columns: d.ConflictColumns}
			for _, c := range d.Copies {
				entry.Rows = append(entry.Rows, conflictRow{RowID: c.RowID, EpisodeID: c.EpisodeID, ArtistID: c.ArtistID, ReleaseID: c.ReleaseID, LabelID: c.LabelID})
			}
			plan.Conflicts = append(plan.Conflicts, entry)
		case kindUndecided:
			s.Undecided++
			s.RowsLeftAlone += len(d.Copies)
			s.UndecidedByReason[d.UndecidedReason]++
			if d.ClockCause != "" {
				s.UndecidedClockCauses[d.ClockCause]++
			}
			entry := undecidedEntry{StationID: d.StationID, ProviderPlayID: d.PlayID, Reason: d.UndecidedReason, ClockCause: d.ClockCause}
			for _, c := range d.Copies {
				entry.Rows = append(entry.Rows, rowRef{RowID: c.RowID, EpisodeID: c.EpisodeID})
			}
			plan.Undecided = append(plan.Undecided, entry)
		case kindDecided:
			s.RowsKept++
			s.RowsToRemove += len(d.Removed)
			switch d.Rule {
			case ruleFiling:
				s.PlaysByFiling++
				if d.ClockKeptRowID != 0 && d.ClockKeptRowID != d.Kept.RowID {
					s.FilingClockDisagree++
				}
			case ruleClock:
				s.PlaysByClock++
				s.ClockCauses[d.ClockCause]++
			case ruleTieBreak:
				s.PlaysByTieBreak++
				s.ClockCauses[d.ClockCause]++
			}
			p := plannedPlay{
				StationID: d.StationID, ProviderPlayID: d.PlayID, Rule: d.Rule, ClockCause: d.ClockCause,
				ClockKeptRowID: d.ClockKeptRowID, Kept: rowRef{RowID: d.Kept.RowID, EpisodeID: d.Kept.EpisodeID},
			}
			for _, r := range d.Removed {
				p.Removed = append(p.Removed, rowRef{RowID: r.RowID, EpisodeID: r.EpisodeID})
				removedPerEpisode[r.EpisodeID]++
				if snap.Episodes[r.EpisodeID].PlaylistState != catalogm.RadioPlaylistStateComplete && answers[r.EpisodeID].PlayIDs[d.PlayID] {
					s.RowsRefetchMayRestore++
				}
			}
			if !d.KeptRowUpdate.empty() {
				m := d.KeptRowUpdate
				p.KeptRowUpdate = &m
				s.Moves.add(countUpdate(m))
			}
			for _, col := range d.Fields.FilledFromNewest {
				s.FilledFromNewest[col]++
			}
			for _, col := range d.Fields.KeptValueStays {
				s.KeptValueStays[col]++
			}
			for _, col := range d.LinkCompanionsDiffer {
				s.LinkCompanionsDiffer[col]++
			}
			for _, col := range d.Fields.ReportOnly {
				s.ReportOnlyDiffer[col]++
			}
			plan.Plays = append(plan.Plays, p)
		}
	}

	s.EpisodesLosingPlays = len(removedPerEpisode)
	for id, removed := range removedPerEpisode {
		e := snap.Episodes[id]
		if e.RowsBefore-removed <= 0 {
			s.EpisodesLeftEmpty = append(s.EpisodesLeftEmpty, emptyEpisode{
				EpisodeID: id, ExternalID: e.ExternalID, ShowName: e.ShowName, AirDate: e.AirDate,
				StartsAt: e.StartsAt, PlaysBefore: e.RowsBefore,
			})
		}
	}
	sort.Slice(s.EpisodesLeftEmpty, func(i, j int) bool { return s.EpisodesLeftEmpty[i].EpisodeID < s.EpisodesLeftEmpty[j].EpisodeID })
	return plan
}

// countUpdate counts one planned kept-row update.
func countUpdate(m keptRowUpdate) moveCounts {
	c := moveCounts{PlaysWithMove: 1}
	if m.Artist != nil {
		c.Artist++
	}
	if m.Release != nil {
		c.Release++
	}
	if m.Label != nil {
		c.Label++
	}
	if m.AdminSource != nil {
		c.AdminSource++
	}
	for _, f := range m.Fills {
		c.countFill(f.Column)
	}
	return c
}

// countFill counts one value filled into one kept row's column.
func (c *moveCounts) countFill(column string) {
	if c.Fills == nil {
		c.Fills = map[string]int{}
	}
	c.Fills[column]++
	c.KeptRowsWithFill = 1
	if slices.Contains(mbColumns, column) {
		c.KeptRowsWithMBIDFill = 1
	}
}

// writePlanFile writes the plan to a new file; it never replaces an existing
// one, so a reviewed plan cannot be overwritten by a later run.
func writePlanFile(path string, plan planFile) error {
	raw, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("creating plan file: %w", err)
	}
	_, werr := f.Write(append(raw, '\n'))
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(path)
		return fmt.Errorf("writing plan file: %w", werr)
	}
	return nil
}

// readPlanFile reads and validates a plan. Any malformed entry rejects the
// whole plan.
func readPlanFile(path string) (*planFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading plan file: %w", err)
	}
	return parsePlan(raw)
}

// parsePlan parses and validates a plan's bytes.
func parsePlan(raw []byte) (*planFile, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var plan planFile
	if err := dec.Decode(&plan); err != nil {
		return nil, fmt.Errorf("parsing plan file: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("parsing plan file: trailing data after the plan")
	}
	if err := validatePlan(&plan); err != nil {
		return nil, fmt.Errorf("plan file rejected: %w", err)
	}
	return &plan, nil
}

// validatePlan checks the invariants the apply step relies on: the plan names
// the KEXP API that decided it; each play keeps one row and removes at least
// one other; each row id and each (play, episode) pair appears once in the
// whole plan; every kept-row update names one of its play's removed rows and
// only known columns and values; and the summary's kept and removed row
// counts are the plays' own, so the summary the owner approved describes the
// rows apply removes.
func validatePlan(plan *planFile) error {
	if plan.Command != planCommand || plan.FormatVersion != planFormatVersion {
		return fmt.Errorf("not a %s plan of format %d (command %q, format %d)", planCommand, planFormatVersion, plan.Command, plan.FormatVersion)
	}
	if strings.TrimSpace(plan.KEXPSource) == "" {
		return errors.New("the plan does not name the KEXP API that decided it")
	}
	rowsSeen := map[uint]bool{}
	playsSeen := map[string]bool{}
	for i, p := range plan.Plays {
		where := fmt.Sprintf("play %d (provider_play_id %q)", i, p.ProviderPlayID)
		if strings.TrimSpace(p.ProviderPlayID) == "" || p.StationID == 0 {
			return fmt.Errorf("%s: missing station or provider_play_id", where)
		}
		key := fmt.Sprintf("%d/%s", p.StationID, p.ProviderPlayID)
		if playsSeen[key] {
			return fmt.Errorf("%s: listed twice", where)
		}
		playsSeen[key] = true
		if !slices.Contains([]string{ruleFiling, ruleClock, ruleTieBreak}, p.Rule) {
			return fmt.Errorf("%s: unknown rule %q", where, p.Rule)
		}
		if len(p.Removed) == 0 {
			return fmt.Errorf("%s: removes no row", where)
		}
		episodes := map[uint]bool{}
		removed := map[uint]bool{}
		for _, r := range append([]rowRef{p.Kept}, p.Removed...) {
			if r.RowID == 0 || r.EpisodeID == 0 {
				return fmt.Errorf("%s: row or episode id missing", where)
			}
			if rowsSeen[r.RowID] {
				return fmt.Errorf("%s: row %d appears more than once in the plan", where, r.RowID)
			}
			rowsSeen[r.RowID] = true
			if episodes[r.EpisodeID] {
				return fmt.Errorf("%s: two rows under episode %d", where, r.EpisodeID)
			}
			episodes[r.EpisodeID] = true
		}
		for _, r := range p.Removed {
			removed[r.RowID] = true
		}
		if p.KeptRowUpdate != nil {
			if err := validateUpdate(*p.KeptRowUpdate, removed); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		}
	}
	removedRows := len(rowsSeen) - len(plan.Plays)
	if removedRows != plan.Summary.RowsToRemove || len(plan.Plays) != plan.Summary.RowsKept {
		return fmt.Errorf("the summary says %d rows to remove and %d kept, but the plays name %d and %d",
			plan.Summary.RowsToRemove, plan.Summary.RowsKept, removedRows, len(plan.Plays))
	}
	return nil
}

func validateUpdate(m keptRowUpdate, removed map[uint]bool) error {
	if m.empty() {
		return errors.New("empty kept-row update")
	}
	validStates := []string{catalogm.RadioPlayMatchStateUnmatched, catalogm.RadioPlayMatchStateMatched, catalogm.RadioPlayMatchStateAmbiguous, catalogm.RadioPlayMatchStateNoMatch}
	if a := m.Artist; a != nil && (!removed[a.FromRowID] || a.ArtistID == 0 || !slices.Contains(validStates, a.MatchState)) {
		return errors.New("invalid artist move")
	}
	if r := m.Release; r != nil && (!removed[r.FromRowID] || r.ReleaseID == 0 || (r.LinkSource != nil && !slices.Contains(catalogm.RadioPlayReleaseLinkSources, *r.LinkSource))) {
		return errors.New("invalid release move")
	}
	if m.Release != nil && m.AdminSource != nil {
		return errors.New("release move and admin mark together")
	}
	if l := m.Label; l != nil && (!removed[l.FromRowID] || l.LabelID == 0) {
		return errors.New("invalid label move")
	}
	if a := m.AdminSource; a != nil && (!removed[a.FromRowID] || a.ReleaseID == 0) {
		return errors.New("invalid admin mark")
	}
	columns := map[string]bool{}
	for _, f := range m.Fills {
		if !isFillColumn(f.Column) || columns[f.Column] || !removed[f.FromRowID] || strings.TrimSpace(f.Value) == "" {
			return fmt.Errorf("invalid fill for %q", f.Column)
		}
		if f.Column == rawColumnReleaseYear {
			if _, err := strconv.ParseInt(f.Value, 10, 32); err != nil {
				return fmt.Errorf("invalid fill for %q: %q is not a year", f.Column, f.Value)
			}
		}
		columns[f.Column] = true
	}
	return nil
}

// filingLabel and filingLegend print rule 1 as kexpPlayBelongs applies it,
// so the owner can check that a play stays under the show it aired in.
const filingLabel = "Decided by KEXP's answer (filed under that broadcast, or unfiled within its window)"

var filingLegend = fmt.Sprintf(`  (each holder's answer lists the plays KEXP files under its broadcast, plus plays KEXP
  filed under no broadcast that aired from that broadcast's start to its end: KEXP's end
  time, or %s after the start when KEXP gives none or an unusable one; and an unfiled
  play whose air time cannot be read is listed by every holder whose request, which
  reaches a little before the start and past the end, returns it. The play stays in the
  one holder whose answer lists it)
`, humanHours(catalog.KEXPPlaylistWindowFallback))

// humanHours writes a whole number of hours as words a person reads, such as
// "five hours".
func humanHours(d time.Duration) string {
	words := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"}
	h := int(d / time.Hour)
	if d%time.Hour != 0 || h < 0 || h >= len(words) {
		return d.String()
	}
	if h == 1 {
		return "one hour"
	}
	return words[h] + " hours"
}

// printSummary writes the human-readable summary of a plan.
func printSummary(w io.Writer, s planSummary) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	p("=== Plan summary ===\n")
	p("Rows in scope (every copy of a doubled play): %d\n", s.RowsInScope)
	p("Distinct doubled plays:                       %d\n", s.DistinctPlays)
	p("Rows to remove:                               %d\n", s.RowsToRemove)
	p("Rows kept (one per decided play):             %d\n", s.RowsKept)
	p("Rows left alone (conflicts and undecided):    %d\n", s.RowsLeftAlone)
	p("\n%s: %d\n", filingLabel, s.PlaysByFiling)
	p("%s", filingLegend)
	p("  of which the clock would keep another row:  %d\n", s.FilingClockDisagree)
	p("Decided by the clock:                         %d\n", s.PlaysByClock)
	p("Decided by the lower episode id (same start): %d\n", s.PlaysByTieBreak)
	p("%-50s %6s %10s\n", "Why KEXP's answers named no single holder:", "clock", "undecided")
	for _, cause := range clockCauses {
		p("  %-48s %6d %10d\n", cause, s.ClockCauses[cause], s.UndecidedClockCauses[cause])
	}
	p("\nKept rows given what removed copies carry:    %d plays\n", s.Moves.PlaysWithMove)
	p("  artist links (with match_state):            %d\n", s.Moves.Artist)
	p("  release links (with release_link_source):   %d\n", s.Moves.Release)
	p("  label links:                                %d\n", s.Moves.Label)
	p("  kept releases marked admin:                 %d\n", s.Moves.AdminSource)
	p("  moved links whose removed copies differ in:\n")
	for _, col := range linkCompanionColumns {
		p("    %-46s %d\n", col, s.LinkCompanionsDiffer[col])
	}
	p("  kept rows with an empty value filled:       %d\n", s.Moves.KeptRowsWithFill)
	p("  kept rows with a MusicBrainz id filled:     %d\n", s.Moves.KeptRowsWithMBIDFill)
	p("Plays whose copies differ in a MusicBrainz id: %d\n", s.PlaysWithMBIDsDiffer)
	p("\nDecided plays by column (a difference here never stops a removal):\n")
	p("  %-26s %8s %22s %18s\n", "column", "filled", "filled from newest of", "kept value stays")
	p("  %-26s %8s %22s %18s\n", "", "", "disagreeing copies", "over a different")
	for _, col := range fillColumns {
		p("  %-26s %8d %22d %18d\n", col, s.Moves.Fills[col], s.FilledFromNewest[col], s.KeptValueStays[col])
	}
	p("  copies differ, report only:\n")
	for _, col := range reportColumns {
		p("    %-46s %d\n", col, s.ReportOnlyDiffer[col])
	}
	p("\nConflicts left alone:                         %d\n", s.Conflicts)
	for _, col := range linkColumns {
		p("  differ in %-36s %d\n", col, s.ConflictsByColumn[col])
	}
	p("  of which a holder started too recently:     %d\n", s.ConflictsWithRecentHolder)
	p("Undecided, left alone:                        %d\n", s.Undecided)
	for _, reason := range undecidedReasons {
		p("  %-48s %d\n", reason, s.UndecidedByReason[reason])
	}
	p("\nEpisodes that lose plays:                     %d\n", s.EpisodesLosingPlays)
	p("Episodes left with no plays:                  %d\n", len(s.EpisodesLeftEmpty))
	for _, e := range s.EpisodesLeftEmpty {
		start := "no start time"
		if e.StartsAt != nil {
			start = e.StartsAt.UTC().Format(time.RFC3339)
		}
		p("  episode %d (KEXP %s) %q air date %s, starts %s, plays before %d\n", e.EpisodeID, e.ExternalID, e.ShowName, e.AirDate, start, e.PlaysBefore)
	}
	p("\nRows to remove that a later fetch may store again (episode not complete,\n")
	p("  its KEXP answer lists the play):            %d\n", s.RowsRefetchMayRestore)
	p("\nKEXP playlist fetches made:                   %d (failed %d)\n", s.Fetch.Fetched, s.Fetch.Failed)
	p("KEXP answers reused from the cache:           %d\n", s.Fetch.FromCache)
	p("Episodes with no KEXP broadcast id:           %d\n", s.Fetch.NotFetchable)
	p("KEXP HTTP requests made:                      %d (404 not found %d, failed %d)\n", s.KEXPHTTPRequests, s.KEXPHTTPNotFound, s.KEXPHTTPFailures)
}
