package catalog

import (
	"fmt"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// entity_former_slugs maps a slug an entity of a family in formerSlugFamilies
// no longer answers at to the entity that now stands for it. The table's
// triggers record a slug change and drop a slug a live row takes; the merges in
// this package record the loser's slug against the winner; the shared
// entity-ref inventory moves a merged loser's rows to the winner and drops a
// deleted entity's rows, which for a tag MergeTags and dropFormerSlugs do on
// this table alone. So a row always names an entity id, never a slug, and
// the slug served for it is the entity's live one: every former slug is one
// redirect from its page.

// formerSlugFamily is one entity family entity_former_slugs records.
type formerSlugFamily struct {
	// table is the family's table. Interpolated into SQL, so it MUST stay a
	// literal in formerSlugFamilies.
	table string
	// servedWhere, when set, is the predicate a row of table must meet for
	// its page to be served to the public, with servedArg bound to it. The
	// former slug lookup reads it from here for every family; the existence
	// probe (Exists) reads it from here for shows. It names its columns
	// unqualified, so it may name only columns entity_former_slugs does not
	// have (never created_at or entity_id).
	servedWhere string
	servedArg   any
}

// formerSlugFamilies is every entity type entity_former_slugs holds. The
// table's CHECK constraint and its triggers name the same values
// (TestFamiliesMatchTheSchema).
var formerSlugFamilies = map[polymorphicEntityType]formerSlugFamily{
	entityTypeShow:     {table: "shows", servedWhere: "status = ?", servedArg: catalogm.ShowStatusApproved},
	entityTypeVenue:    {table: "venues"},
	entityTypeArtist:   {table: "artists"},
	entityTypeRelease:  {table: "releases"},
	entityTypeLabel:    {table: "labels"},
	entityTypeFestival: {table: "festivals"},
	entityTypeTag:      {table: "tags"},
}

// formerSlugEntityByPrefix maps the existence probe's {entity_type} path value
// to the family it names. It is a literal so TestFamiliesMatchTheSchema can
// hold it to formerSlugFamilies.
var formerSlugEntityByPrefix = map[string]polymorphicEntityType{
	"shows":     entityTypeShow,
	"venues":    entityTypeVenue,
	"artists":   entityTypeArtist,
	"releases":  entityTypeRelease,
	"labels":    entityTypeLabel,
	"festivals": entityTypeFestival,
	"tags":      entityTypeTag,
}

// upsertFormerSlugTail ends every write of an entity_former_slugs row from Go:
// a slug already recorded follows its latest owner. The table's trigger
// function carries the same clause in SQL.
const upsertFormerSlugTail = `
	ON CONFLICT (entity_type, former_slug)
	DO UPDATE SET entity_id = EXCLUDED.entity_id, created_at = now()`

// lookupFormerSlug resolves a former slug of entity to the entity that stands
// for it now: its id and its live slug. The id is 0 when the slug is not a
// former slug of that family, when the entity no longer exists or is not
// served, and when its live slug is empty, equal to the former slug, or reads
// as an id. A segment that reads as an id is never looked up.
func lookupFormerSlug(db *gorm.DB, entity polymorphicEntityType, slug string) (id uint, currentSlug string, err error) {
	family, ok := formerSlugFamilies[entity]
	if !ok {
		return 0, "", fmt.Errorf("former slug lookup: %q keeps no former slugs", string(entity))
	}
	if _, isID := parseEntityIDSegment(slug); slug == "" || isID {
		return 0, "", nil
	}

	args := []any{string(entity), slug}
	served := ""
	if family.servedWhere != "" {
		// Unqualified: its column (status) exists on the entity table and not
		// on entity_former_slugs, so it resolves to the entity's.
		served = " AND " + family.servedWhere
		args = append(args, family.servedArg)
	}
	// #nosec G201 -- the table and the predicate come from formerSlugFamilies,
	// never from caller input; the type, the slug and the predicate's value are
	// bound parameters.
	query := fmt.Sprintf(`
		SELECT e.id, e.slug
		  FROM entity_former_slugs f
		  JOIN %s e ON e.id = f.entity_id
		 WHERE f.entity_type = ?
		   AND f.former_slug = ?
		   AND e.slug IS NOT NULL
		   AND e.slug <> ''
		   AND e.slug <> f.former_slug%s
		 LIMIT 1`, family.table, served)

	var row struct {
		ID   uint
		Slug string
	}
	if err := db.Raw(query, args...).Scan(&row).Error; err != nil {
		return 0, "", fmt.Errorf("former slug lookup: %w", err)
	}
	if _, isID := parseEntityIDSegment(row.Slug); row.ID == 0 || isID {
		return 0, "", nil
	}
	return row.ID, row.Slug, nil
}

// VenueForFormerSlug resolves a former venue slug to the venue that stands for
// it now. See lookupFormerSlug for when the id is 0.
func (s *VenueService) VenueForFormerSlug(slug string) (venueID uint, currentSlug string, err error) {
	if s.db == nil {
		return 0, "", fmt.Errorf("database not initialized")
	}
	return lookupFormerSlug(s.db, entityTypeVenue, slug)
}

// recordMergedAwaySlug points the losing entity's slug at the winner. It runs
// inside the merge's transaction, before the loser is deleted. A loser with no
// slug records nothing. Every merge of a family that keeps former slugs calls
// it: MergeVenues, MergeArtists, MergeDuplicateShow and MergeTags; the venue merge's
// set-based duplicate show delete records through moveDuplicateShowSlugs
// instead. It refuses a family that is not mergeable(), which has no merge to
// call it.
func recordMergedAwaySlug(tx *gorm.DB, entity polymorphicEntityType, winnerID, loserID uint) error {
	family, ok := formerSlugFamilies[entity]
	if !ok {
		return fmt.Errorf("record merged slug: %q keeps no former slugs", string(entity))
	}
	if !entity.mergeable() {
		return fmt.Errorf("record merged slug: %q has no merge path", string(entity))
	}
	if winnerID == 0 || loserID == 0 || winnerID == loserID {
		return fmt.Errorf("record merged slug: winner and loser must be two distinct %ss (got %d, %d)",
			string(entity), winnerID, loserID)
	}
	// #nosec G201 -- the table comes from formerSlugFamilies, never from caller
	// input; the type and both ids are bound parameters.
	stmt := fmt.Sprintf(`
		INSERT INTO entity_former_slugs (entity_type, former_slug, entity_id)
		SELECT ?, l.slug, ?
		  FROM %s l
		 WHERE l.id = ?
		   AND l.slug IS NOT NULL
		   AND l.slug <> ''`, family.table) + upsertFormerSlugTail
	if err := tx.Exec(stmt, string(entity), winnerID, loserID).Error; err != nil {
		return fmt.Errorf("record merged %s slug: %w", string(entity), err)
	}
	return nil
}

// dropFormerSlugs removes every former slug of the entities ids, for a delete
// that does not run sweepEntityRefsForDelete. It runs in the delete's
// transaction after the entities' rows are deleted: a slug change that commits
// first is then visible here, and a later one finds no row to change.
func dropFormerSlugs(tx *gorm.DB, entity polymorphicEntityType, ids ...uint) error {
	if _, ok := formerSlugFamilies[entity]; !ok {
		return fmt.Errorf("drop former slugs: %q keeps no former slugs", string(entity))
	}
	if err := tx.Exec("DELETE FROM entity_former_slugs WHERE entity_type = ? AND entity_id IN ?",
		string(entity), ids).Error; err != nil {
		return fmt.Errorf("drop %s former slugs: %w", string(entity), err)
	}
	return nil
}
