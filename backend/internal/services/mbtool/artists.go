package mbtool

import (
	"strings"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// HasIDSQL is true for a row of artists a that has a MusicBrainz id.
const HasIDSQL = "btrim(coalesce(a.musicbrainz_artist_id, '')) <> ''"

// OnlyMusicBrainzSQL is true for a row of release_labels rl whose every source is
// MusicBrainz. It is false when no source is recorded.
const OnlyMusicBrainzSQL = `coalesce((SELECT bool_and(said.source = '` + catalogm.ConnectionFactSourceMusicBrainz + `') FROM release_label_assertions said
	WHERE said.release_id = rl.release_id AND said.label_id = rl.label_id), false)`

// CountedShowSQL is true for a row of shows s that is approved and not cancelled.
var CountedShowSQL = shared.PublicShowPredicateSQL("s") + " AND " + shared.UncancelledShowPredicateSQL("s")

// UpcomingRule says in words what UpcomingSQL selects.
const UpcomingRule = "approved, not cancelled, dated at or after the moment of the read"

// UpcomingSQL selects id and next_show of every artist a with an upcoming show
// for which where holds, by the rule of report-musicbrainz-labels --order
// next-show. The moment of the read is the transaction's start.
func UpcomingSQL(where string) string {
	return `
SELECT a.id, MIN(s.event_date) AS next_show
FROM artists a
JOIN show_artists sa ON sa.artist_id = a.id
JOIN shows s ON s.id = sa.show_id
WHERE ` + CountedShowSQL + ` AND s.event_date >= now() AND ` + where + `
GROUP BY a.id`
}

// LinkColumn is one link column of an artist.
type LinkColumn struct {
	Field string
	// Value is the stored value without the space around it. A blank one is empty.
	Value string
	// URL is the web address Value stands for, since a column may hold a bare
	// handle. It is empty when Value stands for none.
	URL string
}

// LinkColumns gives every link column of an artist, the empty ones included.
func LinkColumns(s catalogm.Social) []LinkColumn {
	columns := []LinkColumn{}
	for _, c := range []struct {
		field string
		value *string
	}{
		{"website", s.Website}, {"bandcamp", s.Bandcamp}, {"spotify", s.Spotify}, {"instagram", s.Instagram},
		{"facebook", s.Facebook}, {"twitter", s.Twitter}, {"youtube", s.YouTube}, {"soundcloud", s.SoundCloud},
	} {
		column := LinkColumn{Field: c.field}
		if c.value != nil {
			column.Value = strings.TrimSpace(*c.value)
		}
		if column.Value != "" {
			column.URL, _ = utils.ResolveStoredSocialValue(c.field, column.Value)
		}
		columns = append(columns, column)
	}
	return columns
}
