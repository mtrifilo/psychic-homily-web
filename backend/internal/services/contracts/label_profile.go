package contracts

// The label profile's rules. Each list holds only the items that clear its
// floor, at most its cap, so a label with too little data gets an empty list
// and the page hides the line or section.
const (
	// LabelProfileMaxSound caps LabelProfile.Sound.
	LabelProfileMaxSound = 5
	// LabelProfileMinArtistsPerTag is the fewest roster artists that must carry
	// a genre tag for it to be listed in Sound.
	LabelProfileMinArtistsPerTag = 2

	// LabelProfileMaxBasedIn caps LabelProfile.BasedIn.
	LabelProfileMaxBasedIn = 3
	// LabelProfileMinArtistsPerCity is the fewest roster artists a home city
	// needs to be listed in BasedIn.
	LabelProfileMinArtistsPerCity = 2

	// LabelProfileMaxHeardOn caps LabelProfile.HeardOn.
	LabelProfileMaxHeardOn = 3
	// LabelProfileMinPlaysPerStation is the fewest plays of the label a station
	// needs to be listed in HeardOn.
	LabelProfileMinPlaysPerStation = 2

	// LabelProfileMaxLabelMates caps LabelProfile.LabelMates. It bounds the
	// response only: the page shows the first few and opens the rest in place,
	// and LabelMateTotal counts past the cap.
	LabelProfileMaxLabelMates = 100
	// LabelProfileMinSharedArtists is the fewest shared roster artists another
	// label needs to be listed in LabelMates.
	LabelProfileMinSharedArtists = 2
	// LabelProfileSharedArtistNames is how many shared artists a mate names.
	LabelProfileSharedArtistNames = 2
)

// LabelProfile is the label page's profile: what the roster sounds like, where
// it is based, which stations play the label, and which labels share its
// artists.
//
// The roster is the label's artist_labels rows on both sides; a release on a
// label does not put its artist on the roster. No list is ever nil.
type LabelProfile struct {
	Sound          []LabelSoundTag       `json:"sound" doc:"Genre tags carried by at least 2 roster artists, most artists first, at most 5. Empty when the label has a genre tag of its own: its own tags replace these."`
	BasedIn        []LabelBasedInCity    `json:"based_in" doc:"Home cities of the roster with at least 2 roster artists, most artists first, at most 3. A US metro counts as its principal city. Two cities can share a name when their states differ; at most one of them has no state."`
	HeardOn        []LabelHeardOnStation `json:"heard_on" doc:"Radio stations with at least 2 plays of the label, most plays first, at most 3"`
	LabelMates     []LabelMate           `json:"label_mates" doc:"Other labels sharing at least 2 roster artists with this one, most shared first, at most 100"`
	LabelMateTotal int                   `json:"label_mate_total" doc:"How many labels share at least 2 roster artists with this one, including any past the label_mates cap" example:"7"`
}

// LabelSoundTag is one genre tag the roster shares.
type LabelSoundTag struct {
	TagID       uint   `json:"tag_id"`
	Name        string `json:"name" example:"post-punk"`
	Slug        string `json:"slug" doc:"The /tags/{slug} path segment" example:"post-punk"`
	ArtistCount int    `json:"artist_count" doc:"Roster artists carrying the tag" example:"9"`
}

// LabelBasedInCity is one home city of the roster: a US metro by its principal
// city, or the stored city of artists outside every metro.
type LabelBasedInCity struct {
	Slug        string `json:"slug,omitempty" doc:"Scene slug, the /scenes/{slug} path segment. Absent when the city has no scene page." example:"phoenix-az"`
	City        string `json:"city" example:"Phoenix"`
	State       string `json:"state,omitempty" doc:"US state code. Absent for a city outside the US or with no state stored." example:"AZ"`
	SharesName  bool   `json:"shares_name" doc:"Another city in the list has the same name, in any spelling, so this one needs its state printed if it has one"`
	ArtistCount int    `json:"artist_count" doc:"Roster artists based in the city, or anywhere in its metro" example:"12"`
}

// LabelHeardOnStation is one station that plays the label. Plays count as the
// artist and release "As heard on" reads count them: every radio_plays row
// whose label_id is the label.
type LabelHeardOnStation struct {
	StationID   uint   `json:"station_id"`
	StationName string `json:"station_name" example:"KEXP"`
	StationSlug string `json:"station_slug" doc:"The /radio/{station_slug} path segment" example:"kexp"`
	PlayCount   int    `json:"play_count" doc:"Plays of the label on this station" example:"41"`
}

// LabelMate is another label that shares roster artists with this one.
type LabelMate struct {
	ID                uint     `json:"id"`
	Slug              string   `json:"slug" example:"sub-pop"`
	Name              string   `json:"name" example:"Sub Pop"`
	SharedArtistCount int      `json:"shared_artist_count" doc:"Artists on both rosters" example:"3"`
	SharedArtistNames []string `json:"shared_artist_names" doc:"The first 2 shared artists, A to Z"`
}

// LabelProfileReader reads a label's profile.
type LabelProfileReader interface {
	// GetLabelProfile returns the label's profile. A missing label is
	// apperrors.ErrLabelNotFound.
	GetLabelProfile(labelID uint) (*LabelProfile, error)
}
