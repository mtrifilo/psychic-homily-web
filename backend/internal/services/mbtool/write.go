package mbtool

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ArtistRow is one artist to write: some columns go from Before, exactly as
// stored, to After. nil is NULL, and a column that is in neither stays.
type ArtistRow struct {
	ArtistID uint               `json:"artist_id"`
	Before   map[string]*string `json:"before"`
	After    map[string]*string `json:"after"`
}

// WriteArtists gives each artist the values in After where the ones in Before
// are still stored, or returns an error for the caller to roll back on. columns
// are all that a row may name; they go into the statement as they are.
//
// It moves updated_at, as an edit through the API does: the artist's page shows
// these columns, and updated_at is the sitemap's lastmod.
func WriteArtists(tx *gorm.DB, columns []string, rows []ArtistRow) error {
	if len(rows) == 0 {
		return nil
	}
	var set, unchanged []string
	for _, column := range columns {
		set = append(set, fmt.Sprintf(`%[1]s = CASE WHEN v."after" -> '%[1]s' IS NULL THEN a.%[1]s ELSE n.%[1]s END`, column))
		unchanged = append(unchanged, fmt.Sprintf(`(v."before" -> '%[1]s' IS NULL OR a.%[1]s IS NOT DISTINCT FROM b.%[1]s)`, column))
	}
	doc, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	// The populated records give each value its column's type.
	res := tx.Exec(`
UPDATE artists a SET updated_at = @now, `+strings.Join(set, ", ")+`
FROM jsonb_to_recordset(CAST(@rows AS jsonb)) AS v(artist_id bigint, "before" jsonb, "after" jsonb)
CROSS JOIN LATERAL jsonb_populate_record(NULL::artists, v."before") b
CROSS JOIN LATERAL jsonb_populate_record(NULL::artists, v."after") n
WHERE a.id = v.artist_id AND `+strings.Join(unchanged, " AND "), map[string]any{"rows": string(doc), "now": time.Now().UTC()})
	if res.Error != nil {
		return fmt.Errorf("writing the values: %w", res.Error)
	}
	if res.RowsAffected != int64(len(rows)) {
		return fmt.Errorf("writing the values: %d artists changed, the plan has %d", res.RowsAffected, len(rows))
	}
	return nil
}
