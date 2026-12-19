package pagerefresh

import (
	"regexp"
	"slices"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The receiver is frontend/lib/internal-revalidate.ts. The values below mirror
// it, and frontend_sync_test.go fails when the two drift.
const (
	// maxEntriesPerRequest is the receiver's MAX_ENTITIES_PER_REQUEST: a
	// request with more entries is refused whole.
	maxEntriesPerRequest = 100

	// maxSlugLength is the receiver's MAX_SLUG_LENGTH.
	maxSlugLength = 200
)

// slugPattern is the receiver's SLUG_PATTERN. A slug it rejects is never sent:
// the receiver would skip the entry, so sending it only costs a request.
var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// entry is one element of the receiver's "entities" array. Type is the fact's
// entity_type, which is the receiver's name for the same entity.
type entry struct {
	Type    string `json:"type"`
	Slug    string `json:"slug"`
	Renamed bool   `json:"renamed,omitempty"`
}

// entityKey identifies one entity across the facts of a claim.
type entityKey struct {
	entityType string
	id         uint
}

// entityChange is every claimed fact about one entity, collapsed.
type entityChange struct {
	key entityKey
	// facts are the claimed rows, in claim order.
	facts []catalogm.PageRefreshQueueItem
	// formerSlugs are the distinct non-empty former_slug values, in claim
	// order.
	formerSlugs []string
}

// collapse groups claimed facts by entity, keeping the order in which each
// entity first appears and every distinct former slug.
func collapse(items []catalogm.PageRefreshQueueItem) []*entityChange {
	var changes []*entityChange
	byKey := make(map[entityKey]*entityChange)
	for _, item := range items {
		key := entityKey{entityType: item.EntityType, id: item.EntityID}
		change, ok := byKey[key]
		if !ok {
			change = &entityChange{key: key}
			byKey[key] = change
			changes = append(changes, change)
		}
		change.facts = append(change.facts, item)
		if item.FormerSlug != nil && *item.FormerSlug != "" && !slices.Contains(change.formerSlugs, *item.FormerSlug) {
			change.formerSlugs = append(change.formerSlugs, *item.FormerSlug)
		}
	}
	return changes
}

// entriesFor is the one place a change becomes what the receiver is sent.
//
// It sends the entity's current slug, read when the run sends, and each
// distinct former slug, skipping any slug the receiver would reject and any
// former slug equal to the current one. A change with no usable slug yields no
// entry.
//
// renamed is true only for an artist or label change that carries a former
// slug. The queue records a former slug only when the entity's slug changed or
// its row was deleted. An artist or label fact without one may come from a
// credit or label-link write or from a name change that kept the slug, and
// the queue does not tell those apart, so it is sent as a plain entry: a name
// change that keeps the slug does not reach the pages that embed the name. A
// release is never sent as renamed.
func entriesFor(change *entityChange, currentSlug string) []entry {
	renamed := len(change.formerSlugs) > 0 &&
		(change.key.entityType == catalogm.PageRefreshEntityArtist ||
			change.key.entityType == catalogm.PageRefreshEntityLabel)

	var entries []entry
	add := func(slug string) {
		if usableSlug(slug) {
			entries = append(entries, entry{Type: change.key.entityType, Slug: slug, Renamed: renamed})
		}
	}
	add(currentSlug)
	// formerSlugs are already distinct, so the current slug is the only
	// duplicate one can be.
	for _, former := range change.formerSlugs {
		if former != currentSlug {
			add(former)
		}
	}
	return entries
}

// usableSlug reports whether the receiver accepts slug.
func usableSlug(slug string) bool {
	return len(slug) <= maxSlugLength && slugPattern.MatchString(slug)
}
