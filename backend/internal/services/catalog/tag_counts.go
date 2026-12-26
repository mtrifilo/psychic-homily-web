package catalog

import (
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// =============================================================================
// A TAG'S DISPLAYED COUNT IS ALSO ITS ORDERING KEY
// =============================================================================
//
// The /tags listing renders a number beside every tag and orders the listing by
// popularity, and the two have to be the same expression. When they are not, the
// page is SELECTED on one key and SHOWN with another: a tag displaying 0 sits
// above a tag displaying 40, and a reader who can see the order but not the
// gated rows learns from the position that the 0 is not really 0. Ordering by a
// count that includes withheld rows publishes those rows as a rank.
//
// So each facet scope has ONE aggregate, built here. The listing LEFT JOINs it to
// order itself and then reads the same aggregate for the numbers it prints.
// `tags.usage_count`, the denormalised column, is not the ordering key for either
// public tag listing, GET /tags or GET /tags/search; services/shared/tag_usage.go
// names the places it is still read and why none of them is this.
//
// EVERY SCOPE IS PUBLIC TIER. These listings are anonymous, and a shared ranking
// that varied by credential would report the difference between two callers.

// tagUsageCountAlias is the alias the listing binds the count aggregate to.
// Distinct from `tags` and from every table the aggregates name, so the join
// cannot shadow the outer query's own alias.
const tagUsageCountAlias = "tag_usage_counts"

// tagUsageCountQuery is a (tag_id, count) aggregate over ALL tags in one facet
// scope, carried as SQL plus binds so the same statement can be read for the
// numbers and joined for the ordering. A bind may itself be a *gorm.DB, which
// GORM renders in place as a subquery.
//
// Unrestricted by tag id: the ordering is computed before the page is chosen, so
// an aggregate that only knew the page's tags could not have selected it.
type tagUsageCountQuery struct {
	sql  string
	args []interface{}
}

// countsFor returns the aggregate restricted to tagIDs, as tag_id → count.
//
// A tag with no counted rows is ABSENT from the map, and callers read a missing
// key as zero, which is the same contract shared.ListedTagUsageCounts states.
func (q tagUsageCountQuery) countsFor(db *gorm.DB, tagIDs []uint) (map[uint]int64, error) {
	out := make(map[uint]int64, len(tagIDs))
	if db == nil || len(tagIDs) == 0 {
		return out, nil
	}
	type countRow struct {
		TagID uint
		Count int64
	}
	var rows []countRow
	args := append(append([]interface{}{}, q.args...), tagIDs)
	err := db.Raw(
		"SELECT tag_id, count FROM ("+q.sql+") AS "+tagUsageCountAlias+" WHERE tag_id IN ?",
		args...,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.TagID] = r.Count
	}
	return out, nil
}

// leftJoin renders the aggregate as a LEFT JOIN onto tagIDExpr, plus its binds.
//
// LEFT, so a tag the aggregate counts nothing for still appears in the listing
// with a NULL the ORDER BY coalesces to zero. An inner join would drop it, and a
// tag applied only to gated entities would then vanish from a listing that has
// always shown it.
//
// tagIDExpr is SQL the CALLER controls and is a literal in the calling code.
func (q tagUsageCountQuery) leftJoin(tagIDExpr string) (string, []interface{}) {
	return "LEFT JOIN (" + q.sql + ") " + tagUsageCountAlias +
		" ON " + tagUsageCountAlias + ".tag_id = " + tagIDExpr, q.args
}

// orderBySQL is the popularity ordering over this aggregate: the visible count
// descending, name ascending as the tiebreaker the listing has always used.
func tagUsageCountOrderBySQL() string {
	return "COALESCE(" + tagUsageCountAlias + ".count, 0) DESC, tags.name ASC"
}

// visibleTagUsageCountQuery returns the aggregate for one facet scope.
//
// entityType empty is the GLOBAL count the /tags browse renders. Otherwise the
// count is scoped to that entity type, and for show and festival it is
// TRANSITIVE through the lineup, because no show carries a genre tag directly
// and a facet reading 0 beside three matching shows dead-ends the reader.
//
// The show scope counts UPCOMING shows only, because the one list it filters
// (/shows) lists only those. cities narrows it to the active city filter and is
// ignored for every other type.
//
// WHICH TYPES ARE TRANSITIVE is artistLineupJunctions' decision, read here
// rather than restated as a switch: a second list of the same two types is a
// second place for the pair to disagree, and disagreeing means a type routed to
// a builder that has no junction for it.
func (s *TagService) visibleTagUsageCountQuery(entityType string, cities []contracts.CityStateFilter) tagUsageCountQuery {
	if entityType == "" {
		sql, args := shared.ListedTagUsageCountSQL()
		return tagUsageCountQuery{sql: sql, args: args}
	}
	if _, transitive := artistLineupJunctions[entityType]; transitive {
		return transitiveArtistTagUsageQuery(s.db, entityType, cities)
	}
	return directEntityTypeTagUsageQuery(entityType)
}

// directEntityTypeTagUsageQuery counts entity_tags rows of one entity type.
//
// THE TAGGED ENTITY'S OWN RULE, from the registry, spliced unconditionally: this
// count is rendered on the same anonymous listing whose membership is filtered,
// so counting rows the listing withholds would report by subtraction how many
// carry each tag. It is the gate every other count on a tag's pages takes
// (shared.ListedEntityTagsSQL), which counts a collection's rows only where the
// tag page lists the collection, so there is no per-type branch here to keep in
// step with the registry.
//
// `show` and `festival` never reach this function: visibleTagUsageCountQuery
// routes both to the transitive branch.
func directEntityTypeTagUsageQuery(entityType string) tagUsageCountQuery {
	return tagUsageCountQuery{
		sql: "SELECT entity_tags.tag_id AS tag_id, COUNT(*) AS count" +
			" FROM entity_tags WHERE entity_tags.entity_type = ?" +
			" AND " + shared.ListedEntityTagsSQL("entity_tags") +
			" GROUP BY entity_tags.tag_id",
		args: []interface{}{entityType},
	}
}

// artistLineupJunctions is the lineup table each transitively-counted container
// type is billed through, keyed by the registry's own entity-type spelling.
//
// One key means one entry: within this file the junction table and its container
// column are read from the container type rather than passed beside it, so a
// caller cannot pair `show` with the festival junction and get a count that
// silently answers about the wrong table.
var artistLineupJunctions = map[string]struct {
	table             string
	containerIDColumn string
}{
	catalogm.TagEntityShow:     {"show_artists", "show_id"},
	catalogm.TagEntityFestival: {"festival_artists", "festival_id"},
}

// artistLineupArtistIDColumn is the artist column on every lineup junction.
const artistLineupArtistIDColumn = "artist_id"

// transitiveArtistTagUsageQuery counts DISTINCT container entities (shows or
// festivals) whose lineup includes an artist carrying the tag, among the
// containers countedContainerSQL admits.
//
// A containerEntityType with no lineup junction counts NOTHING rather than
// counting everything, which is the same direction the visibility registry's own
// zero value takes. visibleTagUsageCountQuery routes on this same map, so the
// branch is unreachable through it; it is the answer for a caller that arrives
// another way.
func transitiveArtistTagUsageQuery(db *gorm.DB, containerEntityType string, cities []contracts.CityStateFilter) tagUsageCountQuery {
	junction, ok := artistLineupJunctions[containerEntityType]
	if !ok {
		return tagUsageCountQuery{sql: "SELECT 0::bigint AS tag_id, 0::bigint AS count WHERE FALSE"}
	}
	containerID := junction.table + "." + junction.containerIDColumn
	counted, countedArgs := countedContainerSQL(db, containerEntityType, containerID, cities)
	// Placeholders bind by POSITION, so the artist type (in the JOIN) is appended
	// before the container's arguments (in the WHERE that follows it).
	args := []interface{}{catalogm.TagEntityArtist}
	args = append(args, countedArgs...)
	return tagUsageCountQuery{
		sql: "SELECT entity_tags.tag_id AS tag_id," +
			" COUNT(DISTINCT " + containerID + ") AS count" +
			" FROM " + junction.table +
			" JOIN entity_tags ON entity_tags.entity_type = ?" +
			" AND entity_tags.entity_id = " + junction.table + "." + artistLineupArtistIDColumn +
			" WHERE " + counted +
			" GROUP BY entity_tags.tag_id",
		args: args,
	}
}

// countedContainerSQL returns the condition, plus its binds, that the container
// at containerIDExpr is one its facet counts.
//
// A SHOW is counted when the public /shows list would list it, asked of the
// list's own predicates (upcomingShowPredicates: status, cities, venue-local
// day) as a subquery, never restated here, so the two cannot disagree about which
// shows are upcoming. No calendar window is applied: under a month or day address
// the list is narrower than this count. Cancelled shows are counted because that list
// keeps them.
//
// ANY OTHER container carries its own visibility rule from the registry, which
// is TRUE for a type with no rule and an EXISTS probe for one that has it, so a
// container type that gains a rule gains this term in the same edit.
func countedContainerSQL(db *gorm.DB, containerEntityType, containerIDExpr string, cities []contracts.CityStateFilter) (string, []interface{}) {
	if containerEntityType != catalogm.TagEntityShow {
		return shared.VisibleEntityExistsSQL(containerEntityType, containerIDExpr, contracts.ShowViewer{})
	}
	listed := upcomingShowPredicates(
		db, false,
		&contracts.UpcomingShowsFilter{Cities: cities},
		contracts.ShowCalendarWindow{},
	)
	return containerIDExpr + " IN (?)", []interface{}{
		listed(db.Model(&catalogm.Show{})).Select("shows.id"),
	}
}
