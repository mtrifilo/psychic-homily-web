package contracts

// LabelUpcomingShowsQuery is one read of a label's roster-artist shows: the
// visitor's cities, how many Near rows to return, and the Everywhere page.
type LabelUpcomingShowsQuery struct {
	// NearCities are the cities the visitor counts as near, matched exactly on
	// the show's city and state as the upcoming list's `cities` filter matches
	// them. Empty means no Near group.
	NearCities []CityStateFilter
	// ArtistID, when set, narrows every group and total to the shows billing that
	// roster artist. An artist who is not on the roster has none.
	ArtistID uint
	// NearLimit caps the Near rows returned. The Near total is unaffected.
	NearLimit int
	// Limit and Offset page the Everywhere group.
	Limit  int
	Offset int
}

// LabelUpcomingShowsResult splits a label's upcoming shows into the visitor's
// cities and everywhere, with totals over the whole set.
//
// Invariants:
//   - Near.Shows are the soonest NearLimit shows in the near cities; Near.Total
//     counts every upcoming show in those cities.
//   - Everywhere pages through every upcoming show EXCEPT the returned Near rows,
//     so no show appears in both groups, and a near show past the Near cap is
//     still reachable in Everywhere at its date.
//   - Everywhere.Total == TotalShows - len(Near.Shows).
//
// Paging: Everywhere is defined against the Near rows of the SAME request, so a
// caller paging Everywhere must send the same NearCities and NearLimit on every
// page and keep the Near group it rendered first. Near can still change between
// page reads (a near show passing venue-local midnight, an approval or a
// cancellation), and any show can leave the set at its venue's midnight; either
// shifts the Everywhere offsets, so a later page can skip or repeat rows (up to
// NearLimit from Near alone, more if Everywhere rows also left). A client
// appending pages should drop rows whose id it has already rendered.
type LabelUpcomingShowsResult struct {
	Near       LabelUpcomingShowsGroup
	Everywhere LabelUpcomingShowsGroup
	// TotalShows counts every upcoming show by a roster artist, Near included.
	TotalShows int64
	// TotalCities counts the distinct (city, state) pairs among those shows,
	// ignoring shows with no city.
	TotalCities int64
}

// LabelUpcomingShowsGroup is one group's rows and the size of the set they are
// drawn from.
type LabelUpcomingShowsGroup struct {
	Shows []*ShowResponse
	Total int64
}

// LabelUpcomingShowsReader reads the upcoming shows of a label's roster
// artists.
type LabelUpcomingShowsReader interface {
	// GetLabelUpcomingShows returns the label's roster-artist shows that are
	// approved, not cancelled, and on or after today in each show's own venue
	// zone. A missing label is apperrors.ErrLabelNotFound.
	GetLabelUpcomingShows(labelID uint, query LabelUpcomingShowsQuery) (*LabelUpcomingShowsResult, error)
}
