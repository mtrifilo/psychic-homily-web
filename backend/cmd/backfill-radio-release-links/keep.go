package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"psychic-homily-backend/internal/services/catalog"
)

var keepListHeader = []string{"play_id", "release_id"}

// readKeepList reads the reviewed links as play id to release id. It refuses
// the whole file over one bad row, or when it lists nothing: a review that is
// only partly read would let the run change links a person confirmed.
func readKeepList(path string) (map[uint]uint, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening keep list: %w", err)
	}
	defer func() { _ = f.Close() }()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("reading keep list %s: %w", path, err)
	}
	if len(rows) == 0 || !slices.Equal(rows[0], keepListHeader) {
		return nil, fmt.Errorf("keep list %s must start with the header %s", path, strings.Join(keepListHeader, ","))
	}
	if len(rows) == 1 {
		return nil, fmt.Errorf("keep list %s lists no link", path)
	}
	reviewed := make(map[uint]uint, len(rows)-1)
	for i, row := range rows[1:] {
		playID, playErr := parseID(row[0])
		releaseID, releaseErr := parseID(row[1])
		if err := errors.Join(playErr, releaseErr); err != nil {
			return nil, fmt.Errorf("keep list %s, entry %d: %w", path, i+1, err)
		}
		if _, listed := reviewed[playID]; listed {
			return nil, fmt.Errorf("keep list %s, entry %d: play %d is listed twice", path, i+1, playID)
		}
		reviewed[playID] = releaseID
	}
	return reviewed, nil
}

// parseID parses a database id: a positive number that fits a bigint column.
func parseID(s string) (uint, error) {
	id, err := strconv.ParseUint(s, 10, 63)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("%q is not an id", s)
	}
	return uint(id), nil
}

// writeKeepListReport prints how many of the listed entries were kept, and
// every entry that was not applied.
func writeKeepListReport(out *strings.Builder, r *catalog.RadioReleaseLinkReport, listed int, path string) {
	kept := r.Counts[catalog.RadioReleaseLinkKeptReviewed]
	fmt.Fprintf(out, "--- Reviewed list %s: %d entries, %d kept, %d not applied (these plays are judged as usual) ---\n",
		path, listed, kept, len(r.StaleReviews))
	if beyondLimit := listed - kept - len(r.StaleReviews); beyondLimit > 0 {
		fmt.Fprintf(out, "  %d entries still match but lie beyond --limit\n", beyondLimit)
	}
	for _, s := range r.StaleReviews {
		now := "has no release now"
		switch {
		case s.PlayGone:
			now = "is gone"
		case s.CurrentReleaseID != nil:
			now = fmt.Sprintf("has release %d now", *s.CurrentReleaseID)
		}
		fmt.Fprintf(out, "  play %d (reviewed with release %d) %s\n", s.PlayID, s.ReviewedReleaseID, now)
	}
	fmt.Fprintln(out)
}
