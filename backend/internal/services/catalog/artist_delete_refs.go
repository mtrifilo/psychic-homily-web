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

// artistFKRemainder is what happens to the rows of one foreign key that do not
// refuse the delete.
type artistFKRemainder int

const (
	// artistFKRemainderUndecided is the zero value and never a legal entry.
	artistFKRemainderUndecided artistFKRemainder = iota
	// noRowRemains: every row refuses, so a delete that goes ahead finds none.
	noRowRemains
	// cascadesWithArtist: the foreign key's ON DELETE CASCADE removes them.
	cascadesWithArtist
	// clearedBeforeDelete: the foreign key has no ON DELETE clause, so
	// DeleteArtist removes them itself.
	clearedBeforeDelete
)

// everyRow is the refuseWhen of a column whose every row refuses.
const everyRow = "TRUE"

// artistFKDecision is the decision for one column with a foreign key to artists.
type artistFKDecision struct {
	// column is "table.column". A table with two artist columns has two entries.
	column string
	// refuseWhen is the SQL condition, over the row as r, under which a row
	// refuses the delete. Empty when none does.
	refuseWhen string
	// has completes "Cannot delete artist: it still has ...". Empty when no row
	// refuses.
	has string
	// adminOnly marks rows only admins can see. The refusal names them to an
	// admin only.
	adminOnly bool
	// remainder is what happens to the rows refuseWhen does not match.
	remainder artistFKRemainder
}

// artistLinkStatedOrVoted matches, over artist_relationships r, a link a person
// stated or voted on. auto_derived is false exactly when a source that is not a
// job asserts the link; see joinComputedRelationship.
const artistLinkStatedOrVoted = `NOT r.auto_derived OR EXISTS (
	SELECT 1 FROM artist_relationship_votes v
	WHERE v.source_artist_id = r.source_artist_id
	  AND v.target_artist_id = r.target_artist_id
	  AND v.relationship_type = r.relationship_type)`

const artistLinksHas = "links to other artists that people added or voted on"

// artistFKDecisions holds one entry per column with a foreign key to artists, in
// the order a refusal names them.
//
// A row that records something about the artist, or something a person did,
// refuses the delete. A row a job derives from other rows does not: without the
// artist it means nothing, and the job writes it again for the artists that
// stay. TestEveryArtistForeignKeyHasADeleteDecision compares this list with the
// schema.
var artistFKDecisions = []artistFKDecision{
	// A bill. checkArtistDelete turns this one into ErrArtistHasShows.
	{column: "show_artists.artist_id", refuseWhen: everyRow, has: "shows", remainder: noRowRemains},
	// A credit. The release would stay without its artist.
	{column: "artist_releases.artist_id", refuseWhen: everyRow, has: "releases", remainder: noRowRemains},
	// A place on a label's roster.
	{column: "artist_labels.artist_id", refuseWhen: everyRow, has: "labels", remainder: noRowRemains},
	// A day in a festival's lineup, with its billing and a cited cancellation.
	{column: "festival_artists.artist_id", refuseWhen: everyRow, has: "festival slots", remainder: noRowRemains},
	// The key is SET NULL, which leaves a play marked matched with no artist, and
	// no rematch looks at such a play again (scopePlaysForArtistRematch).
	{column: "radio_plays.artist_id", refuseWhen: everyRow, has: "radio plays", remainder: noRowRemains},
	// Another name an admin added, or the name of an artist merged into this one,
	// which is then the only trace of that artist's name.
	{column: "artist_aliases.artist_id", refuseWhen: everyRow, has: "aliases", remainder: noRowRemains},
	// A person's fact about two artists, and other people's votes on it, belong to
	// the other artist too. A link only jobs assert is cleared.
	{column: "artist_relationships.source_artist_id", refuseWhen: artistLinkStatedOrVoted, has: artistLinksHas, remainder: clearedBeforeDelete},
	{column: "artist_relationships.target_artist_id", refuseWhen: artistLinkStatedOrVoted, has: artistLinksHas, remainder: clearedBeforeDelete},
	// A report a person filed, with the admin's notes. Contributor profiles count
	// them by reporter and by reviewer.
	{column: "artist_reports.artist_id", refuseWhen: everyRow, has: "reports", adminOnly: true, remainder: noRowRemains},
	// A person's suggestion that a radio play is this artist, with their note.
	{column: "radio_play_match_suggestions.suggested_artist_id", refuseWhen: everyRow, has: "suggested radio matches", adminOnly: true, remainder: noRowRemains},
	// An admin's verdict on a found link refuses. One nobody has reviewed is a
	// job's guess about an artist that is going away.
	{
		column:     "artist_link_suggestions.artist_id",
		refuseWhen: "r.status <> '" + catalogm.LinkSuggestionStatusPending + "'",
		has:        "reviewed link suggestions", adminOnly: true, remainder: cascadesWithArtist,
	},

	// Triggers derive it from show_artists, so an artist without shows has none.
	{column: "show_dedup_keys.artist_id", remainder: cascadesWithArtist},
	// How often two artists are played together, computed from radio_plays.
	{column: "radio_artist_affinity.artist_a_id", remainder: cascadesWithArtist},
	{column: "radio_artist_affinity.artist_b_id", remainder: cascadesWithArtist},
	// The label of a computed community. Its members show without one until the
	// next community run.
	{column: "artist_communities.label_artist_id", remainder: cascadesWithArtist},
	// Which weekly roundup announces a release, accrued from a credit. A delivered
	// roundup names the records that remain.
	{column: "artist_release_alert_batch.artist_id", remainder: cascadesWithArtist},
	// When the MusicBrainz pass last had an answer for this artist. Only that pass
	// reads it, to choose its order.
	{column: "musicbrainz_artist_rels_last_answers.artist_id", remainder: cascadesWithArtist},
}

// adminOnlyRecords names adminOnly rows to a caller who is not an admin.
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
		refusal := &artistDeleteRefusal{}
		var has []string
		for _, d := range blocking {
			refusal.blockedBy = append(refusal.blockedBy, d.column)
			name := d.has
			if d.adminOnly && !actor.IsAdmin {
				name = adminOnlyRecords
			}
			if !slices.Contains(has, name) {
				has = append(has, name)
			}
		}
		if slices.Contains(refusal.blockedBy, "show_artists.artist_id") {
			var shows int64
			if err := tx.Model(&catalogm.ShowArtist{}).Where("artist_id = ?", artistID).Count(&shows).Error; err != nil {
				return nil, fmt.Errorf("failed to count the artist's shows: %w", err)
			}
			refusal.err = apperrors.ErrArtistHasShows(artistID, shows)
		} else {
			refusal.err = apperrors.ErrArtistHasRecords(artistID, has)
		}
		return refusal, nil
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

// lockArtistLinks locks the artist's links until the transaction ends.
//
// The lock on the artist row does not cover them: a person adding their fact to
// a computed link changes the link row and nothing else
// (joinComputedRelationship). Behind this lock that person either comes first,
// and the check sees their link, or waits and finds the link gone.
func lockArtistLinks(tx *gorm.DB, artistID uint) error {
	if err := tx.Exec(`
		SELECT 1 FROM artist_relationships
		 WHERE source_artist_id = @id OR target_artist_id = @id
		 ORDER BY source_artist_id, target_artist_id, relationship_type
		   FOR UPDATE`, map[string]any{"id": artistID}).Error; err != nil {
		return fmt.Errorf("failed to lock the artist's links: %w", err)
	}
	return nil
}

// clearComputedArtistLinks deletes the artist's links that only jobs assert;
// their assertion rows cascade. It leaves a link that refuses the delete, and the
// foreign key then fails the delete of the artist.
func clearComputedArtistLinks(tx *gorm.DB, artistID uint) error {
	if err := tx.Exec(`
		DELETE FROM artist_relationships r
		 WHERE (r.source_artist_id = @id OR r.target_artist_id = @id)
		   AND NOT (`+artistLinkStatedOrVoted+`)`, map[string]any{"id": artistID}).Error; err != nil {
		return fmt.Errorf("failed to clear the artist's computed links: %w", err)
	}
	return nil
}
