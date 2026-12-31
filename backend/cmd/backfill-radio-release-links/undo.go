package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
)

// runUndo evaluates (and with confirm, applies) the undo of the live run that
// wrote opts.undoPath, and prints the report.
func runUndo(database *gorm.DB, opts runOptions, out io.Writer) error {
	if err := validateOptions(opts); err != nil {
		return err
	}
	if strings.HasSuffix(opts.undoPath, notAppliedSuffix) {
		return fmt.Errorf("%s lists changes of a run that rolled back; there is nothing to undo", opts.undoPath)
	}
	rows, err := readChangeList(opts.undoPath)
	if err != nil {
		return err
	}
	changes, err := parseAppliedChanges(rows)
	if err != nil {
		return fmt.Errorf("change list %s: %w", opts.undoPath, err)
	}
	report, err := catalog.UndoRadioReleaseLinks(database, changes, !opts.confirm)
	if err != nil {
		if errors.Is(err, catalog.ErrRadioReleaseLinkCommitUnknown) {
			return fmt.Errorf("%w; repeat the undo as a dry run: links it already restored are listed as such", err)
		}
		if opts.confirm {
			return fmt.Errorf("%w; nothing was restored", err)
		}
		return err
	}
	if _, err := io.WriteString(out, formatUndoReport(report, opts)); err != nil {
		if opts.confirm {
			return fmt.Errorf("%d links are restored and committed; printing the report failed: %w", len(report.Restorable), err)
		}
		return err
	}
	return nil
}

// parseAppliedChanges reads the rows of a change list, header first, back into
// the links the run replaced. It accepts only what changeListRows writes.
func parseAppliedChanges(rows [][]string) ([]catalog.RadioReleaseLinkApplied, error) {
	changes := make([]catalog.RadioReleaseLinkApplied, 0, len(rows)-1)
	seen := make(map[uint]bool, len(rows)-1)
	for i, row := range rows[1:] {
		change, err := parseAppliedChange(row)
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", i+1, err)
		}
		if seen[change.PlayID] {
			return nil, fmt.Errorf("entry %d: play %d is listed twice", i+1, change.PlayID)
		}
		seen[change.PlayID] = true
		changes = append(changes, change)
	}
	return changes, nil
}

func parseAppliedChange(row []string) (catalog.RadioReleaseLinkApplied, error) {
	field := func(name string) string { return row[slices.Index(changeListHeader, name)] }
	outcome := catalog.RadioReleaseLinkOutcome(field("outcome"))
	to, fromSource := field("to_release_id"), field("from_source")
	var change catalog.RadioReleaseLinkApplied
	var err error
	if change.PlayID, err = parseID(field("play_id")); err != nil {
		return change, fmt.Errorf("play_id: %w", err)
	}
	if change.FromReleaseID, err = parseID(field("from_release_id")); err != nil {
		return change, fmt.Errorf("from_release_id: %w", err)
	}
	if change.EpisodeID, err = parseID(field("episode_id")); err != nil {
		return change, fmt.Errorf("episode_id: %w", err)
	}
	if artist := field("artist_id"); artist != "" {
		artistID, err := parseID(artist)
		if err != nil {
			return change, fmt.Errorf("artist_id: %w", err)
		}
		change.ArtistID = &artistID
	}
	switch {
	case outcome.IsRelink():
		toID, err := parseID(to)
		if err != nil {
			return change, fmt.Errorf("to_release_id: %w", err)
		}
		change.ToReleaseID = &toID
	case outcome.IsRemoval():
		if to != "" {
			return change, fmt.Errorf("a removal with the to_release_id %q", to)
		}
	default:
		return change, fmt.Errorf("%q is not an outcome that changes a link", outcome)
	}
	// The backfill never changes a link an admin chose.
	if fromSource == catalogm.RadioPlayReleaseLinkSourceAdmin ||
		(fromSource != "" && !slices.Contains(catalogm.RadioPlayReleaseLinkSources, fromSource)) {
		return change, fmt.Errorf("%q is not a from_source this command writes", fromSource)
	}
	change.FromSource = fromSource
	return change, nil
}

var undoSkipLabels = map[catalog.RadioReleaseLinkUndoSkipReason]string{
	catalog.RadioReleaseLinkUndoPlayGone:    "the play is gone",
	catalog.RadioReleaseLinkUndoAlreadyDone: "the play already has its earlier link",
	catalog.RadioReleaseLinkUndoPlayChanged: "the play's link was changed since the run",
	catalog.RadioReleaseLinkUndoReleaseGone: "the earlier release no longer exists",
}

func formatUndoReport(r *catalog.RadioReleaseLinkUndoReport, opts runOptions) string {
	out := &strings.Builder{}
	skipCounts := make(map[catalog.RadioReleaseLinkUndoSkipReason]int)
	for _, s := range r.Skipped {
		skipCounts[s.Reason]++
	}
	fmt.Fprintln(out, "=== Summary ===")
	fmt.Fprintf(out, "Changes listed in %s: %d\n", opts.undoPath, len(r.Restorable)+len(r.Skipped))
	fmt.Fprintf(out, "  %-60s %d\n", "Get their earlier link back:", len(r.Restorable))
	for _, reason := range catalog.RadioReleaseLinkUndoSkipReasons {
		fmt.Fprintf(out, "  %-60s %d\n", "Skipped: "+undoSkipLabels[reason]+":", skipCounts[reason])
	}
	fmt.Fprintln(out)

	fmt.Fprintf(out, "--- Every skipped play (%d) ---\n", len(r.Skipped))
	for _, s := range r.Skipped {
		fmt.Fprintf(out, "  play %d: %s; earlier %s, left by the run %s", s.Change.PlayID, undoSkipLabels[s.Reason],
			formatLink(&s.Change.FromReleaseID, s.Change.FromSource), formatLink(s.Change.ToReleaseID, s.Change.ToSource()))
		if s.Reason != catalog.RadioReleaseLinkUndoPlayGone {
			fmt.Fprintf(out, ", now %s", formatLink(s.CurrentReleaseID, s.CurrentSource))
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintln(out)
	fmt.Fprintf(out, "--- Links that go back although the play has another linked artist since the run (%d) ---\n", len(r.ArtistChanged))
	writeRestoredLinks(out, r.ArtistChanged)
	if opts.verbose {
		fmt.Fprintf(out, "--- Every restored link (%d) ---\n", len(r.Restorable))
		writeRestoredLinks(out, r.Restorable)
	}

	if opts.confirm {
		fmt.Fprintf(out, "LIVE: %d release links restored.\n", len(r.Restorable))
	} else {
		fmt.Fprintln(out, "DRY RUN: no DB writes. Re-run with --confirm to apply.")
	}
	return out.String()
}

func writeRestoredLinks(out *strings.Builder, changes []catalog.RadioReleaseLinkApplied) {
	for _, c := range changes {
		fmt.Fprintf(out, "  play %d: %s -> %s\n", c.PlayID, formatLink(c.ToReleaseID, c.ToSource()), formatLink(&c.FromReleaseID, c.FromSource))
	}
	fmt.Fprintln(out)
}

// formatLink renders a play's release and its source.
func formatLink(releaseID *uint, source string) string {
	if source == "" {
		source = "no source"
	}
	if releaseID == nil {
		return fmt.Sprintf("no release (%s)", source)
	}
	return fmt.Sprintf("release %d (%s)", *releaseID, source)
}
