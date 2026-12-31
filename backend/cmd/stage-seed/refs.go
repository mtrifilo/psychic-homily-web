package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/catalog"
)

// rowSet is a set of catalogue rows by kind. The kinds are the three tables
// the tool creates rows in; everything else it writes hangs off them.
type rowSet struct {
	venues  []int64
	artists []int64
	shows   []int64
}

func (r rowSet) empty() bool {
	return len(r.venues) == 0 && len(r.artists) == 0 && len(r.shows) == 0
}

// catalogKind is one catalogue table with its polymorphic entity_type name and
// the ids of that kind in a set.
type catalogKind struct {
	table, entityType string
	ids               []int64
}

// byKind lists the set's kinds in the order a referenced row is created:
// venues, artists, shows. Deleting walks it backwards.
func (r rowSet) byKind() []catalogKind {
	return []catalogKind{
		{"venues", "venue", r.venues},
		{"artists", "artist", r.artists},
		{"shows", "show", r.shows},
	}
}

func (r rowSet) idsFor(table string) []int64 {
	for _, k := range r.byKind() {
		if k.table == table {
			return k.ids
		}
	}
	return nil
}

// foreignRef is a row the tool did not create that points at a row it is
// about to delete.
type foreignRef struct {
	where string
	count int64
}

func (f foreignRef) String() string {
	return fmt.Sprintf("%s: %d", f.where, f.count)
}

// userOwnedRefTables are the polymorphic tables where a row of a test account
// may name a tool row and goes with it: the tool writes the test user's
// follows, saves and venue alerts, and an agent signed in as a test account
// writes more of the same.
var userOwnedRefTables = []string{"user_bookmarks", "notification_log"}

// userRef is one shape of row, in a table carrying user_id, that can name a
// row of doomed. where has no user condition: foreignRefs counts the rows of
// any other user as foreign, and remove deletes the test accounts' rows.
// Both read this one list, so what the check treats as the tool's own is
// exactly what a delete takes with it.
type userRef struct {
	label, table, where string
	args                []any
}

func userRefs(doomed rowSet) []userRef {
	var refs []userRef
	for _, col := range catalog.EntityRefColumns() {
		if !slices.Contains(userOwnedRefTables, col.Table) {
			continue
		}
		for _, kind := range doomed.byKind() {
			if len(kind.ids) > 0 {
				refs = append(refs, userRef{
					label: col.Table + " (" + kind.entityType + ")", table: col.Table,
					where: "entity_type = ? AND " + col.IDColumn + " = ANY(?)",
					args:  []any{kind.entityType, idArray(kind.ids)},
				})
			}
		}
	}
	for _, kind := range doomed.byKind() {
		if types := catalog.AlertTypesNamingEntity(kind.entityType); len(types) > 0 && len(kind.ids) > 0 {
			refs = append(refs, userRef{
				label: "notification_log alerts naming " + kind.table, table: "notification_log",
				where: "entity_type = ANY(?) AND entity_id = ANY(?)",
				args:  []any{pq.StringArray(types), idArray(kind.ids)},
			})
		}
	}
	if len(doomed.artists) > 0 {
		refs = append(refs, userRef{
			label: "notification_log alerts with an artist subject", table: "notification_log",
			where: "entity_type = ANY(?) AND subject_entity_id = ANY(?)",
			args:  []any{pq.StringArray(catalog.AlertTypesWithArtistSubject()), idArray(doomed.artists)},
		})
	}
	return refs
}

// foreignRefs lists every row outside the tool's own that points at a row of
// doomed. owned is every tool row in the database (doomed is a subset), and
// testUsers are the two test accounts. Deleting doomed is exact only when
// this returns nothing: then the database's cascades reach tool rows alone,
// and no row of anyone else's is left pointing at a deleted id.
//
// Three kinds of reference are walked:
//   - every foreign key into venues, artists and shows, read from the live
//     catalog, so a key added by a later migration is covered without a
//     change here;
//   - every polymorphic (entity_type, id) table in the catalog service's
//     delete inventory, plus the alert rows keyed on their own discriminators;
//   - the id arrays on notification_filters, which carry no key at all.
//
// A referencing row counts as the tool's own only in the tables the tool
// writes: show_venues, show_artists, show_text_acts, show_dedup_keys and
// venue_show_alert_batch between tool rows, and the test accounts' rows in
// userRefs; and in the tables nightly jobs derive from a bill two test artists
// share: that pair's artist_relationships link and its artist_communities
// label. Anything else, including a test account's row in any other table, is
// foreign, so a cleanup refuses rather than guess.
func foreignRefs(tx *gorm.DB, doomed, owned rowSet, testUsers []int64) ([]foreignRef, error) {
	var refs []foreignRef
	add := func(where string, n int64) {
		if n > 0 {
			refs = append(refs, foreignRef{where: where, count: n})
		}
	}

	keys, err := foreignKeysInto(tx)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		ids := doomed.idsFor(k.parent)
		if len(ids) == 0 || slices.Contains(triggerQueueTables, k.child) {
			continue
		}
		own := ownedChildPredicate(k.child, owned)
		// #nosec G201 -- child and column come from pg_catalog and are quoted
		// with pq.QuoteIdentifier; ids and the predicate's arrays are bound.
		q := fmt.Sprintf("SELECT count(*) FROM %s c WHERE c.%s = ANY(?) AND NOT COALESCE((%s), FALSE)",
			pq.QuoteIdentifier(k.child), pq.QuoteIdentifier(k.column), own.sql)
		n, err := count(tx, q, append([]any{idArray(ids)}, own.args...)...)
		if err != nil {
			return nil, fmt.Errorf("references from %s.%s: %w", k.child, k.column, err)
		}
		add(k.child+"."+k.column+" -> "+k.parent, n)
	}
	for _, c := range linkClaims() {
		// #nosec G201 -- table and condition are linkClaims' literals.
		n, err := count(tx, fmt.Sprintf("SELECT count(*) FROM %s x WHERE (x.source_artist_id = ANY(?) OR x.target_artist_id = ANY(?)) AND %s",
			c.table, c.claim.sql), append([]any{idArray(doomed.artists), idArray(doomed.artists)}, c.claim.args...)...)
		if err != nil {
			return nil, fmt.Errorf("references from %s: %w", c.table, err)
		}
		add(c.table+" -> artists", n)
	}

	poly, err := polymorphicRefs(tx, doomed, testUsers)
	if err != nil {
		return nil, err
	}
	refs = append(refs, poly...)
	sort.Slice(refs, func(i, j int) bool { return refs[i].where < refs[j].where })
	return refs, nil
}

// selfRefTables are polymorphic tables whose rows record only a fact about the
// row they name: a former slug that redirects to it. Such a row means nothing
// once its entity is gone, so it goes with a tool row, as the product's own
// delete drops it.
var selfRefTables = []string{"entity_former_slugs"}

// triggerQueueTables are work queues the database's own triggers fill when a
// catalogue row changes or is deleted, so the tool's writes and deletes add
// rows to them that it neither counts as references nor removes: the queue's
// owner consumes them. page_refresh_queue is one (artist renames and
// deletes); it is listed before it reaches every database, and a name that
// matches no table changes nothing.
var triggerQueueTables = []string{"page_refresh_queue"}

// polymorphicTables is every table the final reference check reads with no
// foreign key to hold it still: the catalog inventory's polymorphic tables and
// notification_filters. Every name is a literal.
func polymorphicTables() []string {
	var tables []string
	for _, col := range catalog.EntityRefColumns() {
		if !slices.Contains(tables, col.Table) && !slices.Contains(triggerQueueTables, col.Table) {
			tables = append(tables, col.Table)
		}
	}
	return append(tables, "notification_filters")
}

// polymorphicRefs counts the rows naming doomed that have no foreign key:
// every polymorphic table in the catalog inventory, the alert rows, and the
// notification_filters id arrays. Rows of testUsers in userRefs and rows of
// selfRefTables are the tool's own. A delete runs it again afterwards with no
// test users, because nothing locks these tables: any row it then finds was
// written while the run held its locks.
func polymorphicRefs(tx *gorm.DB, doomed rowSet, testUsers []int64) ([]foreignRef, error) {
	var refs []foreignRef
	add := func(where string, n int64) {
		if n > 0 {
			refs = append(refs, foreignRef{where: where, count: n})
		}
	}
	for _, col := range catalog.EntityRefColumns() {
		if slices.Contains(userOwnedRefTables, col.Table) || slices.Contains(selfRefTables, col.Table) ||
			slices.Contains(triggerQueueTables, col.Table) {
			continue
		}
		for _, kind := range doomed.byKind() {
			if len(kind.ids) == 0 {
				continue
			}
			// #nosec G201 -- table and column are literals from the catalog
			// inventory; values are bound.
			q := fmt.Sprintf("SELECT count(*) FROM %s WHERE entity_type = ? AND %s = ANY(?)", col.Table, col.IDColumn)
			n, err := count(tx, q, kind.entityType, idArray(kind.ids))
			if err != nil {
				return nil, fmt.Errorf("references from %s: %w", col.Table, err)
			}
			add(col.Table+" ("+kind.entityType+")", n)
		}
	}

	users := idArray(testUsers)
	for _, ref := range userRefs(doomed) {
		// #nosec G201 -- table and where come from userRefs' literals.
		q := fmt.Sprintf("SELECT count(*) FROM %s WHERE %s AND NOT COALESCE(user_id = ANY(?), FALSE)", ref.table, ref.where)
		n, err := count(tx, q, append(slices.Clone(ref.args), users)...)
		if err != nil {
			return nil, fmt.Errorf("references from %s: %w", ref.label, err)
		}
		add(ref.label, n)
	}

	for _, arr := range []struct {
		column string
		ids    []int64
	}{{"venue_ids", doomed.venues}, {"artist_ids", doomed.artists}} {
		if len(arr.ids) == 0 {
			continue
		}
		// #nosec G201 -- column is one of the two literals above.
		n, err := count(tx, fmt.Sprintf(
			"SELECT count(*) FROM notification_filters WHERE %s && ?::bigint[]", arr.column),
			idArray(arr.ids))
		if err != nil {
			return nil, fmt.Errorf("notification_filters.%s: %w", arr.column, err)
		}
		add("notification_filters."+arr.column, n)
	}
	return refs, nil
}

// foreignKey is one single-column foreign key into a catalogue table.
type foreignKey struct {
	child, column, parent string
}

// foreignKeysInto reads every foreign key that references venues, artists or
// shows. A multi-column key is an error rather than skipped: the check below
// compares one column, and a key it cannot compare would be a reference it
// silently answers "none" for.
func foreignKeysInto(tx *gorm.DB) ([]foreignKey, error) {
	var rows []struct {
		Child   string `gorm:"column:child"`
		Column  string `gorm:"column:col"`
		Parent  string `gorm:"column:parent"`
		NumCols int    `gorm:"column:ncols"`
	}
	err := tx.Raw(`
		SELECT cc.relname AS child, a.attname AS col, pc.relname AS parent,
		       array_length(c.conkey, 1) AS ncols
		FROM pg_constraint c
		JOIN pg_class cc ON cc.oid = c.conrelid
		JOIN pg_class pc ON pc.oid = c.confrelid
		JOIN pg_namespace pn ON pn.oid = pc.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = c.conkey[1]
		WHERE c.contype = 'f'
		  AND pn.nspname = current_schema()
		  AND pc.relname IN ('venues', 'artists', 'shows')
		ORDER BY cc.relname, a.attname, pc.relname
	`).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("read foreign keys: %w", err)
	}
	keys := make([]foreignKey, 0, len(rows))
	for _, r := range rows {
		if r.NumCols != 1 {
			return nil, fmt.Errorf("refusing: %s has a %d-column foreign key into %s, which this check cannot compare", r.Child, r.NumCols, r.Parent)
		}
		keys = append(keys, foreignKey{child: r.Child, column: r.Column, parent: r.Parent})
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("refusing: found no foreign keys into the catalogue tables, so the schema is not the one this tool knows")
	}
	return keys, nil
}

// clause is a SQL fragment with its bound arguments.
type clause struct {
	sql  string
	args []any
}

// ownedChildPredicate is the condition under which a row of child (aliased c)
// is one of the tool's own link rows. Every other table owns nothing.
func ownedChildPredicate(child string, owned rowSet) clause {
	v, a, s := idArray(owned.venues), idArray(owned.artists), idArray(owned.shows)
	switch child {
	case "show_venues":
		return clause{"c.show_id = ANY(?) AND c.venue_id = ANY(?)", []any{s, v}}
	case "show_artists":
		return clause{"c.show_id = ANY(?) AND c.artist_id = ANY(?) AND (c.venue_id IS NULL OR c.venue_id = ANY(?))", []any{s, a, v}}
	case "show_text_acts":
		return clause{"c.show_id = ANY(?) AND " + ownedTextActSQL("c"), []any{s}}
	case "artist_relationships":
		return derivedArtistLink("c", owned.artists)
	case "artist_communities":
		// The nightly job rebuilds this table whole from the links, so a row
		// labelled by a tool artist holds nobody's data. A community takes in a
		// real artist only over a link that artist_relationships refuses on.
		return clause{"c.label_artist_id = ANY(?)", []any{a}}
	case "show_dedup_keys":
		return clause{"c.show_id = ANY(?) AND c.artist_id = ANY(?) AND c.venue_id = ANY(?)", []any{s, a, v}}
	case "venue_show_alert_batch":
		return clause{"c.venue_id = ANY(?) AND c.show_id = ANY(?)", []any{v, s}}
	case "venue_address_lookups":
		// A memo of one address lookup for that venue alone, written by an
		// admin-run backfill; it records nothing about anyone else.
		return clause{"c.venue_id = ANY(?)", []any{v}}
	}
	return clause{"FALSE", nil}
}

// ownedTextActSQL is the condition under which a text-only name on a tool show
// is the tool's own: one textActName gives. Any other name on that show is
// somebody else's.
func ownedTextActSQL(alias string) string {
	return alias + ".act_name ~ '^" + textActPrefix + "[a-z0-9]+-[a-z-]+-[0-9]+$'"
}

// derivedArtistLink is the condition under which an artist_relationships row is
// what the nightly derivation computes from the shows two test artists share.
func derivedArtistLink(alias string, artists []int64) clause {
	// #nosec G201 -- alias is a literal at every call; values are bound.
	return clause{fmt.Sprintf(`%[1]s.relationship_type = ? AND %[1]s.auto_derived
		AND %[1]s.source_artist_id = ANY(?) AND %[1]s.target_artist_id = ANY(?)`, alias),
		[]any{catalogm.RelationshipTypeSharedBills, idArray(artists), idArray(artists)}}
}

// linkClaim is a table whose rows (aliased x) hang off an artist_relationships
// row by its three-column key, and the condition under which such a row is
// somebody's own say about the link. No foreign key into a catalogue table
// leads to them, so foreignKeysInto does not find these.
type linkClaim struct {
	table string
	claim clause
}

func linkClaims() []linkClaim {
	derivation, _ := catalogm.ComputedRelationshipSource(catalogm.RelationshipTypeSharedBills)
	return []linkClaim{
		{"artist_relationship_votes", clause{"TRUE", nil}},
		{"artist_relationship_assertions", clause{"NOT (x.relationship_type = ? AND x.source = ?)",
			[]any{catalogm.RelationshipTypeSharedBills, derivation}}},
	}
}

// unclaimedDerivedLink is derivedArtistLink for a link that nobody has a
// linkClaim on: the only links clean deletes.
func unclaimedDerivedLink(alias string, artists []int64) clause {
	own := derivedArtistLink(alias, artists)
	for _, c := range linkClaims() {
		// #nosec G201 -- alias and table are literals; values are bound.
		own.sql += fmt.Sprintf(` AND NOT EXISTS (SELECT 1 FROM %[2]s x WHERE x.source_artist_id = %[1]s.source_artist_id
			AND x.target_artist_id = %[1]s.target_artist_id AND x.relationship_type = %[1]s.relationship_type AND `,
			alias, c.table) + c.claim.sql + ")"
		own.args = append(own.args, c.claim.args...)
	}
	return own
}

// idArray binds ids as a Postgres array that is never NULL. A nil slice would
// bind NULL, and x = ANY(NULL) is NULL rather than false, which inside a NOT
// would silently drop the row from a count of foreign references.
func idArray(ids []int64) pq.Int64Array {
	if ids == nil {
		return pq.Int64Array{}
	}
	return pq.Int64Array(ids)
}

func count(tx *gorm.DB, query string, args ...any) (int64, error) {
	var n int64
	err := tx.Raw(query, args...).Scan(&n).Error
	return n, err
}

func describeRefs(refs []foreignRef) string {
	parts := make([]string, len(refs))
	for i, r := range refs {
		parts[i] = r.String()
	}
	return strings.Join(parts, "; ")
}

// venueAlertType is the discriminator of the alert rows the tool writes.
const venueAlertType = notificationm.NotificationEntityVenueShowAlert
