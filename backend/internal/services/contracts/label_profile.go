package contracts

// The label profile's rules. Each list holds only the items that clear its
// floor, at most its cap, so a label with too little data gets an empty list
// and the page hides the line or section.
const (
	// LabelProfileMaxBasedIn caps LabelProfile.BasedIn.
	LabelProfileMaxBasedIn = 3
	// LabelProfileMinArtistsPerMetro is the fewest roster artists a metro needs
	// to be listed in BasedIn.
	LabelProfileMinArtistsPerMetro = 2

	// LabelProfileMaxHeardOn caps LabelProfile.HeardOn.
	LabelProfileMaxHeardOn = 3
	// LabelProfileMinPlaysPerStation is the fewest plays of the label a station
	// needs to be listed in HeardOn.
	LabelProfileMinPlaysPerStation = 2

	// LabelProfileMaxLabelMates caps LabelProfile.LabelMates.
	LabelProfileMaxLabelMates = 5
	// LabelProfileMinSharedArtists is the fewest shared roster artists another
	// label needs to be listed in LabelMates.
	LabelProfileMinSharedArtists = 2
)

// LabelProfile is the label page's profile: where the roster is based, which
// stations play the label, and which labels share its artists.
//
// The roster is the label's artist_labels rows on both sides; a release on a
// label does not put its artist on the roster. No list is ever nil.
type LabelProfile struct {
	BasedIn    []LabelBasedInScene   `json:"based_in" doc:"Home metros of the roster with at least 2 roster artists, each as the scene page that serves it, most artists first, at most 3. Metros with no scene page are left out."`
	HeardOn    []LabelHeardOnStation `json:"heard_on" doc:"Radio stations with at least 2 plays of the label, most plays first, at most 3"`
	LabelMates []LabelMate           `json:"label_mates" doc:"Other labels sharing at least 2 roster artists with this one, most shared first, at most 5"`
}

// LabelBasedInScene is one home metro of the roster, addressed by its scene.
type LabelBasedInScene struct {
	Slug        string `json:"slug" doc:"Scene slug, the /scenes/{slug} path segment" example:"phoenix-az"`
	City        string `json:"city" doc:"The scene's display city" example:"Phoenix"`
	State       string `json:"state" doc:"The scene's display state" example:"AZ"`
	ArtistCount int    `json:"artist_count" doc:"Roster artists based in the scene's metro" example:"12"`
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
	ID                uint   `json:"id"`
	Slug              string `json:"slug" example:"sub-pop"`
	Name              string `json:"name" example:"Sub Pop"`
	SharedArtistCount int    `json:"shared_artist_count" doc:"Artists on both rosters" example:"3"`
}

// LabelProfileReader reads a label's profile.
type LabelProfileReader interface {
	// GetLabelProfile returns the label's profile. A missing label is
	// apperrors.ErrLabelNotFound.
	GetLabelProfile(labelID uint) (*LabelProfile, error)
}
