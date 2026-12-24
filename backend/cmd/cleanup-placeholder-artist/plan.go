package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// writableKey is the only name, as radio_normalize_name returns it, whose
// artist this command writes to. An artist under any other placeholder name is
// listed.
const writableKey = "various artists"

var errNotWritable = errors.New("not the artist this command cleans up")

// rosterRow is one label the artist is on.
type rosterRow struct {
	LabelID          uint       `json:"label_id"`
	LabelName        string     `json:"label_name"`
	Source           string     `json:"source"`
	AssertedByUserID *uint      `json:"asserted_by_user_id"`
	CreatedAt        *time.Time `json:"created_at"`
}

// playRow is one radio play linked to the artist.
type playRow struct {
	PlayID            uint    `json:"play_id"`
	ArtistName        string  `json:"artist_name"`
	TrackTitle        *string `json:"track_title"`
	AirDate           string  `json:"air_date"`
	Station           string  `json:"station"`
	MatchState        string  `json:"match_state"`
	ReleaseID         *uint   `json:"release_id"`
	ReleaseLinkSource *string `json:"release_link_source"`
	MBArtistID        *string `gorm:"column:musicbrainz_artist_id" json:"musicbrainz_artist_id"`
	// ByMBID is set when that id is the artist's own.
	ByMBID bool `gorm:"column:by_mbid" json:"-"`
	// ByHand is set when an audit row says an admin chose this artist.
	ByHand bool `gorm:"column:by_hand" json:"-"`
	// ByHandToRemoved is set when one says an admin chose an artist that no
	// longer exists.
	ByHandToRemoved bool `gorm:"column:by_hand_to_removed" json:"-"`
}

// cleanupPlan is what a confirmed run removes from one artist, and what it
// leaves on it.
type cleanupPlan struct {
	ArtistID   uint
	ArtistName string

	Rosters   []rosterRow // removed, whatever their source
	Plays     []playRow   // unlinked
	HandPlays []playRow   // linked by an admin
	// RemovedHandPlays were linked by an admin to an artist that no longer
	// exists: a merge moved them here, or the matcher linked them again later.
	RemovedHandPlays []playRow
	OtherPlays       []playRow // linked neither by a placeholder credit nor by MusicBrainz id
}

// releaseLinks counts the unlinked plays that also carry a release.
func (p cleanupPlan) releaseLinks() int {
	n := 0
	for _, play := range p.Plays {
		if play.ReleaseID != nil {
			n++
		}
	}
	return n
}

// digest names this plan against one database: the two counts, then a hash of
// every row it removes and keeps. A plan reviewed on one database cannot
// authorize writes on another.
func (p cleanupPlan) digest(target string) (string, error) {
	doc, err := json.Marshal(struct {
		Target string
		Plan   cleanupPlan
	}{target, p})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(doc)
	return fmt.Sprintf("rosters%d-plays%d-%s", len(p.Rosters), len(p.Plays), hex.EncodeToString(sum[:8])), nil
}

// loadPlan reads the plan for one artist. With lock set, the artist and the
// rows the plan names stay locked until the transaction ends.
func loadPlan(tx *gorm.DB, artistID uint, lock bool) (cleanupPlan, error) {
	forUpdate := func(table string) string {
		if !lock {
			return ""
		}
		return " FOR UPDATE OF " + table
	}

	var artist struct {
		ID   uint
		Name string
		Key  string
	}
	res := tx.Raw(`SELECT a.id, a.name, radio_normalize_name(a.name) AS key FROM artists a WHERE a.id = ?`+forUpdate("a"), artistID).Scan(&artist)
	if res.Error != nil {
		return cleanupPlan{}, fmt.Errorf("read artist %d: %w", artistID, res.Error)
	}
	if res.RowsAffected == 0 {
		return cleanupPlan{}, fmt.Errorf("artist %d does not exist: %w", artistID, errNotWritable)
	}
	if artist.Key != writableKey || !catalog.IsPlaceholderArtistName(artist.Name) {
		return cleanupPlan{}, fmt.Errorf("artist %d is %q, not \"Various Artists\": %w", artistID, clean(artist.Name), errNotWritable)
	}
	plan := cleanupPlan{ArtistID: artist.ID, ArtistName: artist.Name}

	if err := tx.Raw(`
SELECT al.label_id, l.name AS label_name, al.source, al.asserted_by_user_id, al.created_at
FROM artist_labels al
JOIN labels l ON l.id = al.label_id
WHERE al.artist_id = ?
ORDER BY al.label_id`+forUpdate("al"), artistID).Scan(&plan.Rosters).Error; err != nil {
		return cleanupPlan{}, fmt.Errorf("read rosters: %w", err)
	}

	// The matcher links neither a placeholder credit nor, through a MusicBrainz
	// id, an artist named by one, so a play it linked either way is removed.
	//
	// A bulk link writes one audit row for a credit, not one per play, so every
	// play of that credit that existed when it was written counts as by hand.
	// A merge moves a play to the surviving artist and leaves the audit row with
	// the removed artist's id, so an id no artist has keeps the play too, apart.
	handLink := func(chosenArtist string) string {
		return `EXISTS (
           SELECT 1 FROM audit_logs au
           WHERE au.entity_type = @entity
             AND ` + chosenArtist + `
             AND ((au.action = @link AND au.entity_id = p.id)
               OR (au.action = 'bulk_link_radio_plays'
                   AND au.metadata->>'artist_name' = p.artist_name
                   AND au.created_at >= p.created_at)))`
	}
	var plays []playRow
	if err := tx.Raw(`
SELECT p.id AS play_id, p.artist_name, p.track_title, e.air_date::text AS air_date, st.name AS station,
       p.match_state, p.release_id, p.release_link_source, p.musicbrainz_artist_id,
       COALESCE(btrim(p.musicbrainz_artist_id) = a.musicbrainz_artist_id, false) AS by_mbid,
       `+handLink(`au.metadata->>@artistKey = p.artist_id::text`)+` AS by_hand,
       `+handLink(`au.metadata->>@artistKey IS NOT NULL
             AND NOT EXISTS (SELECT 1 FROM artists x WHERE x.id::text = au.metadata->>@artistKey)`)+` AS by_hand_to_removed
FROM radio_plays p
JOIN artists a ON a.id = p.artist_id
JOIN radio_episodes e ON e.id = p.episode_id
JOIN radio_shows s ON s.id = e.show_id
JOIN radio_stations st ON st.id = s.station_id
WHERE p.artist_id = @artist
ORDER BY p.id`+forUpdate("p"), map[string]any{
		"entity":    contracts.AuditEntityRadioPlay,
		"artistKey": contracts.AuditMetaArtistID,
		"link":      contracts.AuditActionLinkRadioPlay,
		"artist":    artistID,
	}).Scan(&plays).Error; err != nil {
		return cleanupPlan{}, fmt.Errorf("read plays: %w", err)
	}
	for _, p := range plays {
		switch {
		case p.ByHand:
			plan.HandPlays = append(plan.HandPlays, p)
		case p.ByHandToRemoved:
			plan.RemovedHandPlays = append(plan.RemovedHandPlays, p)
		case !p.ByMBID && !catalog.CreditNamesPlaceholder(p.ArtistName):
			plan.OtherPlays = append(plan.OtherPlays, p)
		default:
			plan.Plays = append(plan.Plays, p)
		}
	}
	return plan, nil
}

// applyPlan removes exactly the plan's rows, or returns an error for the caller
// to roll back on. Unlinked plays go back to 'unmatched', so the next rematch
// judges them under the current rules.
func applyPlan(tx *gorm.DB, plan cleanupPlan) error {
	if len(plan.Rosters) > 0 {
		labelIDs := make([]uint, len(plan.Rosters))
		for i, r := range plan.Rosters {
			labelIDs[i] = r.LabelID
		}
		res := tx.Exec(`DELETE FROM artist_labels WHERE artist_id = ? AND label_id IN ?`, plan.ArtistID, labelIDs)
		if err := wantRows("roster rows", res, len(labelIDs)); err != nil {
			return err
		}
	}
	if len(plan.Plays) > 0 {
		playIDs := make([]uint, len(plan.Plays))
		for i, p := range plan.Plays {
			playIDs[i] = p.PlayID
		}
		res := tx.Exec(`UPDATE radio_plays SET artist_id = NULL, match_state = ? WHERE artist_id = ? AND id IN ?`,
			catalogm.RadioPlayMatchStateUnmatched, plan.ArtistID, playIDs)
		if err := wantRows("plays", res, len(playIDs)); err != nil {
			return err
		}
	}
	return nil
}

func wantRows(what string, res *gorm.DB, want int) error {
	if res.Error != nil {
		return fmt.Errorf("remove %s: %w", what, res.Error)
	}
	if res.RowsAffected != int64(want) {
		return fmt.Errorf("remove %s: %d changed, the plan has %d", what, res.RowsAffected, want)
	}
	return nil
}

// holdings are the rows one artist has, for the report.
type holdings struct {
	ID             uint
	Name           string
	Slug           string
	Shows          int64
	Festivals      int64
	Rosters        int64
	ReleaseCredits int64
	Plays          int64
	Aliases        int64
	Follows        int64
	Links          string
}

const holdingsSQL = `
SELECT a.id, a.name, COALESCE(a.slug, '') AS slug,
  (SELECT COUNT(*) FROM show_artists x WHERE x.artist_id = a.id) AS shows,
  (SELECT COUNT(*) FROM festival_artists x WHERE x.artist_id = a.id) AS festivals,
  (SELECT COUNT(*) FROM artist_labels x WHERE x.artist_id = a.id) AS rosters,
  (SELECT COUNT(*) FROM artist_releases x WHERE x.artist_id = a.id) AS release_credits,
  (SELECT COUNT(*) FROM radio_plays x WHERE x.artist_id = a.id) AS plays,
  (SELECT COUNT(*) FROM artist_aliases x WHERE x.artist_id = a.id) AS aliases,
  (SELECT COUNT(*) FROM user_bookmarks x WHERE x.entity_type = 'artist' AND x.entity_id = a.id AND x.action = 'follow') AS follows,
  COALESCE((SELECT string_agg(t.relationship_type || '=' || t.n, ' ' ORDER BY t.relationship_type)
     FROM (SELECT relationship_type, COUNT(*) AS n FROM artist_relationships x
           WHERE a.id IN (x.source_artist_id, x.target_artist_id) GROUP BY relationship_type) t), '') AS links
FROM artists a
WHERE radio_normalize_name(a.name) IN ?
ORDER BY a.id`

// loadHoldings lists every artist whose name is a placeholder.
func loadHoldings(tx *gorm.DB) ([]holdings, error) {
	var out []holdings
	if err := tx.Raw(holdingsSQL, catalog.PlaceholderArtistKeys()).Scan(&out).Error; err != nil {
		return nil, fmt.Errorf("list placeholder-named artists: %w", err)
	}
	// The key also takes in names whose non-Latin part it drops.
	return slices.DeleteFunc(out, func(h holdings) bool { return !catalog.IsPlaceholderArtistName(h.Name) }), nil
}
