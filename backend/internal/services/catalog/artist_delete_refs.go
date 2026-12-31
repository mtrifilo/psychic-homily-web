package catalog

import (
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// This file is the rule for which artists may be deleted (checkArtistDelete),
// and the decision it rests on for every foreign key to artists.
//
// Nearly all of those keys CASCADE or SET NULL, so the database lets the delete
// through and takes the rows with it. artistFKDecisions says, per column, which
// rows refuse the delete instead. The references without a foreign key are in
// entityRefDeleteDispositions, and entity_delete_gate.go reads those for a
// non-admin.

// showArtistsArtistID is the column checkArtistDelete reports as
// ErrArtistHasShows.
const showArtistsArtistID = "show_artists.artist_id"

// everyRow is the refuseWhen of a column whose every row refuses.
const everyRow = "TRUE"

// artistFKDecision is the decision for one column with a foreign key to artists.
type artistFKDecision struct {
	// column is "table.column". A table with two artist columns has two entries.
	column string
	// refuseWhen is the SQL condition, over the row as r, under which a row
	// refuses the delete. Empty when none does. The rows it does not match go with
	// the artist: by the foreign key's ON DELETE CASCADE, or for
	// artist_relationships, whose keys have none, by clearComputedArtistLinks.
	//
	// A condition on a column that an UPDATE can change needs its writers ordered
	// against the delete by a lock; see the locks in DeleteArtist.
	refuseWhen string
	// has completes "Cannot delete artist: it still has ...". Empty when no row
	// refuses.
	has string
	// adminOnly marks rows only admins can see. The refusal names them to an
	// admin only; anybody else hears adminOnlyRecords when nothing else refuses.
	adminOnly bool
}

// artistLinkRefuses matches, over artist_relationships r, a link that refuses the
// delete: one a person stated or voted on, or a band membership read from
// MusicBrainz, which states a fact about both artists and which no pass can write
// again once one of them is gone. auto_derived is false exactly when a source that
// is not a job asserts the link; see joinComputedRelationship.
const artistLinkRefuses = `NOT r.auto_derived
	OR r.relationship_type IN ('` + catalogm.RelationshipTypeMemberOf + `', '` + catalogm.RelationshipTypeSideProject + `')
	OR EXISTS (
		SELECT 1 FROM artist_relationship_votes v
		WHERE v.source_artist_id = r.source_artist_id
		  AND v.target_artist_id = r.target_artist_id
		  AND v.relationship_type = r.relationship_type)`

const artistLinksHas = "links to other artists"

// artistFKDecisions holds one entry per column with a foreign key to artists, in
// the order a refusal names them.
//
// A row that records something about the artist, or something a person did,
// refuses the delete. A row a job derives from other rows does not: without the
// artist it means nothing, and the job writes it again for the artists that
// stay. TestEveryArtistForeignKeyHasADeleteDecision compares this list with the
// schema.
var artistFKDecisions = []artistFKDecision{
	// A bill.
	{column: showArtistsArtistID, refuseWhen: everyRow, has: "shows"},
	// A credit. The release would stay without its artist.
	{column: "artist_releases.artist_id", refuseWhen: everyRow, has: "releases"},
	// A place on a label's roster.
	{column: "artist_labels.artist_id", refuseWhen: everyRow, has: "labels"},
	// A day in a festival's lineup, with its billing and a cited cancellation.
	{column: "festival_artists.artist_id", refuseWhen: everyRow, has: "festival slots"},
	// The key is SET NULL, which leaves a play marked matched with no artist, and
	// no rematch looks at such a play again (scopePlaysForArtistRematch).
	{column: "radio_plays.artist_id", refuseWhen: everyRow, has: "radio plays"},
	// Another name an admin added, or the name of an artist merged into this one,
	// which is then the only trace of that artist's name.
	{column: "artist_aliases.artist_id", refuseWhen: everyRow, has: "aliases"},
	// A person's fact about two artists, and other people's votes on it, belong to
	// the other artist too. A link computed from shows, plays or rosters is cleared.
	{column: "artist_relationships.source_artist_id", refuseWhen: artistLinkRefuses, has: artistLinksHas},
	{column: "artist_relationships.target_artist_id", refuseWhen: artistLinkRefuses, has: artistLinksHas},
	// Old reports people filed, with the admin's notes; contributor profiles count
	// them. The table has no writer (community.ArtistReport): a new report goes to
	// entity_reports, which does not refuse. No screen clears an old one.
	{column: "artist_reports.artist_id", refuseWhen: everyRow, has: "reports", adminOnly: true},
	// An admin's verdict on a found link refuses. One nobody has reviewed is a
	// job's guess about an artist that is going away. No screen clears a
	// reviewed one.
	{
		column:     "artist_link_suggestions.artist_id",
		refuseWhen: "r.status <> '" + catalogm.LinkSuggestionStatusPending + "'",
		has:        "reviewed link suggestions", adminOnly: true,
	},

	// Triggers derive it from show_artists, so an artist without shows has none.
	{column: "show_dedup_keys.artist_id"},
	// How often two artists are played together, computed from radio_plays.
	{column: "radio_artist_affinity.artist_a_id"},
	{column: "radio_artist_affinity.artist_b_id"},
	// The label of a computed community. Its members show without one until the
	// next community run.
	{column: "artist_communities.label_artist_id"},
	// Which weekly roundup announces a release, accrued from a credit. A delivered
	// roundup names the records that remain.
	{column: "artist_release_alert_batch.artist_id"},
	// When the MusicBrainz pass last had an answer for this artist. Only that pass
	// reads it, to choose its order.
	{column: "musicbrainz_artist_rels_last_answers.artist_id"},
}

// adminOnlyRecords stands for adminOnly rows to a caller who is not an admin.
const adminOnlyRecords = "records only admins can see"

// artistDeleteRefusal is why an artist may not be deleted.
type artistDeleteRefusal struct {
	err *apperrors.ArtistError
	// blockedBy names the columns or tables that refused, for the log.
	blockedBy []string
}

// checkArtistDelete is the one rule for whether actor may delete the artist. It
// returns nil when they may. DeleteArtist enforces it, and an edit of a show
// offers only artists it accepts (replaceShowArtists).
//
// Rows in artistFKDecisions refuse everyone, admins too. Other people's
// engagement (entity_delete_gate.go) refuses a non-admin.
//
// It takes no lock, so its answer holds only as long as the caller's locks do.
func checkArtistDelete(tx *gorm.DB, artistID uint, actor contracts.EntityDeleteActor) (*artistDeleteRefusal, error) {
	blocking, err := artistFKRowsRefusingDelete(tx, artistID)
	if err != nil {
		return nil, err
	}
	if len(blocking) > 0 {
		return refuseOverRecords(tx, artistID, blocking, actor)
	}

	if actor.IsAdmin {
		return nil, nil
	}
	engaged, err := tablesWithOtherUsersEngagement(tx, entityTypeArtist, artistID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if len(engaged) > 0 {
		return &artistDeleteRefusal{
			err:       apperrors.ErrArtistHasOtherUsersEngagement(artistID),
			blockedBy: engaged,
		}, nil
	}
	return nil, nil
}

// refuseOverRecords words the refusal for the decisions that have a refusing row.
// An artist on a bill gets ErrArtistHasShows, whatever else refuses.
func refuseOverRecords(tx *gorm.DB, artistID uint, blocking []artistFKDecision, actor contracts.EntityDeleteActor) (*artistDeleteRefusal, error) {
	refusal := &artistDeleteRefusal{}
	var has []string
	for _, d := range blocking {
		refusal.blockedBy = append(refusal.blockedBy, d.column)
		if d.adminOnly && !actor.IsAdmin {
			continue
		}
		if !slices.Contains(has, d.has) {
			has = append(has, d.has)
		}
	}
	if len(has) == 0 {
		has = []string{adminOnlyRecords}
	}
	if !slices.Contains(refusal.blockedBy, showArtistsArtistID) {
		refusal.err = apperrors.ErrArtistHasRecords(artistID, has)
		return refusal, nil
	}
	var shows int64
	if err := tx.Model(&catalogm.ShowArtist{}).Where("artist_id = ?", artistID).Count(&shows).Error; err != nil {
		return nil, fmt.Errorf("failed to count the artist's shows: %w", err)
	}
	refusal.err = apperrors.ErrArtistHasShows(artistID, shows)
	return refusal, nil
}

// artistFKRowsRefusingDelete returns the decisions that have a refusing row for
// the artist, in list order.
func artistFKRowsRefusingDelete(tx *gorm.DB, artistID uint) ([]artistFKDecision, error) {
	var selects []string
	for _, d := range artistFKDecisions {
		if d.refuseWhen == "" {
			continue
		}
		table, column, ok := strings.Cut(d.column, ".")
		if !ok {
			return nil, fmt.Errorf("artist delete check: %q is not table.column", d.column)
		}
		// #nosec G201 -- every part comes from the hardcoded list above; the id is
		// a bound parameter.
		selects = append(selects, fmt.Sprintf(
			"SELECT '%s' AS col WHERE EXISTS (SELECT 1 FROM %s r WHERE r.%s = @id AND (%s))",
			d.column, table, column, d.refuseWhen))
	}
	var found []string
	if err := tx.Raw(strings.Join(selects, " UNION ALL "),
		map[string]any{"id": artistID}).Scan(&found).Error; err != nil {
		return nil, fmt.Errorf("failed to check what refers to artist %d: %w", artistID, err)
	}
	var blocking []artistFKDecision
	for _, d := range artistFKDecisions {
		if slices.Contains(found, d.column) {
			blocking = append(blocking, d)
		}
	}
	return blocking, nil
}

// lockLinkSuggestions locks the artist's link suggestions until the transaction
// ends. A verdict being written either comes first, and the check sees it, or
// waits and finds the suggestion gone. Call it after locking the artist, the
// order a merge uses.
func lockLinkSuggestions(tx *gorm.DB, artistID uint) error {
	if err := tx.Exec(`SELECT 1 FROM artist_link_suggestions WHERE artist_id = ? ORDER BY id FOR UPDATE`,
		artistID).Error; err != nil {
		return fmt.Errorf("failed to lock the artist's link suggestions: %w", err)
	}
	return nil
}

// clearComputedArtistLinks deletes the artist's links that do not refuse the
// delete; their assertion rows cascade. It leaves one that does, and the foreign
// key then fails the delete of the artist.
func clearComputedArtistLinks(tx *gorm.DB, artistID uint) error {
	if err := tx.Exec(`
		DELETE FROM artist_relationships r
		 WHERE (r.source_artist_id = @id OR r.target_artist_id = @id)
		   AND NOT (`+artistLinkRefuses+`)`, map[string]any{"id": artistID}).Error; err != nil {
		return fmt.Errorf("failed to clear the artist's computed links: %w", err)
	}
	return nil
}
