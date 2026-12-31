package contracts

// LabelTouringArtistsQuery is one read of a label's artists with a show booked:
// the visitor's cities and how many rows of each group to return.
type LabelTouringArtistsQuery struct {
	// NearCities are matched as LabelUpcomingShowsQuery.NearCities are. Empty
	// means no Near group.
	NearCities []CityStateFilter
	NearLimit  int
	Limit      int
}

// LabelTouringArtist is a roster artist with an upcoming show, and the one show
// its row names.
type LabelTouringArtist struct {
	ID   uint   `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	// Show is the artist's soonest upcoming show, or in the Near group the
	// soonest one in the visitor's cities.
	Show LabelArtistNextShow `json:"show" doc:"The show this row names: the artist's soonest upcoming show, or in the near group their soonest in the given cities"`
	// OtherShowCount is the artist's upcoming shows, anywhere, without Show.
	OtherShowCount int `json:"other_show_count" doc:"The artist's upcoming shows anywhere, the named one not counted"`
	// BilledWithNames are up to two other roster artists on
	// Show's bill, in bill order; BilledWithCount counts all of them.
	BilledWithNames []string `json:"billed_with_names" nullable:"false" doc:"Up to two other roster artists billed on the named show, in bill order"`
	BilledWithCount int      `json:"billed_with_count" doc:"How many other roster artists that show bills"`
}

// LabelTouringArtistsResult is a label's artists with a show booked, one row
// each, with totals over the whole set.
//
// An artist is in one group only: Everywhere leaves out the artists returned in
// Near. An artist past the Near cap is therefore in Everywhere, at their
// soonest show. The totals agree with LabelUpcomingShowsResult for the same
// label and cities.
type LabelTouringArtistsResult struct {
	Near       []LabelTouringArtist
	Everywhere []LabelTouringArtist
	// NearArtists and NearShows count what is in the visitor's cities, past the
	// Near cap too.
	NearArtists int64
	NearShows   int64
	// TotalArtists, TotalShows and TotalCities count everything, Near included.
	TotalArtists int64
	TotalShows   int64
	TotalCities  int64
}

// LabelTouringArtistsReader reads a label's artists with a show booked.
type LabelTouringArtistsReader interface {
	// GetLabelTouringArtists returns the soonest-playing artists of each group.
	// A missing label is apperrors.ErrLabelNotFound.
	GetLabelTouringArtists(labelID uint, query LabelTouringArtistsQuery) (*LabelTouringArtistsResult, error)
}
