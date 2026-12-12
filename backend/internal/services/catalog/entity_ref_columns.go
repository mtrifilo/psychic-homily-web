package catalog

import "slices"

// EntityRefColumn is one polymorphic reference to a catalog entity: rows of
// Table whose entity_type is the entity's type name ("show", "venue",
// "artist", ...) and whose IDColumn holds its id.
type EntityRefColumn struct {
	Table    string
	IDColumn string
}

// EntityRefColumns returns every polymorphic reference table the delete path
// walks, for a caller outside this package that must find every row naming an
// entity before it removes one. It reads the same inventory as the delete
// sweep and the inertness gate, which the schema-coverage tests keep complete,
// so a table added there reaches this caller too. Table and IDColumn are
// hardcoded literals, safe to interpolate into SQL.
func EntityRefColumns() []EntityRefColumn {
	refs := entityRefsWalkedOnDelete()
	out := make([]EntityRefColumn, 0, len(refs))
	for _, ref := range refs {
		out = append(out, EntityRefColumn{Table: ref.table, IDColumn: ref.idCol})
	}
	return out
}

// AlertTypesNamingEntity returns the notification_log discriminators whose
// entity_id holds an id of entityType although the discriminator is not
// entityType itself: an artist show alert names a show, a venue show alert
// names a venue. The walk over EntityRefColumns, keyed on
// entity_type = entityType, cannot see these rows.
func AlertTypesNamingEntity(entityType string) []string {
	return slices.Clone(alertTypesKeyedOnEntity[polymorphicEntityType(entityType)])
}

// AlertTypesWithArtistSubject returns the notification_log discriminators
// whose subject_entity_id holds an artist id.
func AlertTypesWithArtistSubject() []string {
	return slices.Clone(artistSubjectAlertTypes)
}
