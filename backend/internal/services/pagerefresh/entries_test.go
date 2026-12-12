package pagerefresh

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

func fact(id uint, entityType string, entityID uint, formerSlug string) catalogm.PageRefreshQueueItem {
	item := catalogm.PageRefreshQueueItem{ID: id, EntityType: entityType, EntityID: entityID}
	if formerSlug != "" {
		item.FormerSlug = &formerSlug
	}
	return item
}

func changeOf(items ...catalogm.PageRefreshQueueItem) *entityChange {
	changes := collapse(items)
	if len(changes) != 1 {
		panic("changeOf takes facts about one entity")
	}
	return changes[0]
}

func TestCollapse_GroupsByEntityAndKeepsEveryDistinctFormerSlug(t *testing.T) {
	changes := collapse([]catalogm.PageRefreshQueueItem{
		fact(1, catalogm.PageRefreshEntityRelease, 7, ""),
		fact(2, catalogm.PageRefreshEntityArtist, 7, "old-name"),
		fact(3, catalogm.PageRefreshEntityRelease, 7, "first-title"),
		fact(4, catalogm.PageRefreshEntityRelease, 7, "second-title"),
		fact(5, catalogm.PageRefreshEntityRelease, 7, "first-title"),
		fact(6, catalogm.PageRefreshEntityArtist, 7, ""),
	})

	if assert.Len(t, changes, 2, "a release and an artist with the same id are different entities") {
		assert.Equal(t, entityKey{catalogm.PageRefreshEntityRelease, 7}, changes[0].key)
		assert.Len(t, changes[0].facts, 4)
		assert.Equal(t, []string{"first-title", "second-title"}, changes[0].formerSlugs)
		assert.Equal(t, entityKey{catalogm.PageRefreshEntityArtist, 7}, changes[1].key)
		assert.Len(t, changes[1].facts, 2)
		assert.Equal(t, []string{"old-name"}, changes[1].formerSlugs)
	}
}

func TestEntriesFor_ReleaseSendsCurrentAndFormerSlugsAndNeverRenamed(t *testing.T) {
	change := changeOf(
		fact(1, catalogm.PageRefreshEntityRelease, 1, "old-title"),
		fact(2, catalogm.PageRefreshEntityRelease, 1, ""),
	)
	assert.Equal(t, []entry{
		{Type: "release", Slug: "new-title"},
		{Type: "release", Slug: "old-title"},
	}, entriesFor(change, "new-title"))
}

func TestEntriesFor_ReleaseWithoutFormerSlugSendsItsCurrentSlug(t *testing.T) {
	change := changeOf(fact(1, catalogm.PageRefreshEntityRelease, 1, ""))
	assert.Equal(t, []entry{{Type: "release", Slug: "a-record"}}, entriesFor(change, "a-record"))
}

func TestEntriesFor_DeletedReleaseSendsOnlyItsFormerSlug(t *testing.T) {
	change := changeOf(fact(1, catalogm.PageRefreshEntityRelease, 1, "gone-record"))
	assert.Equal(t, []entry{{Type: "release", Slug: "gone-record"}}, entriesFor(change, ""))
}

func TestEntriesFor_ArtistOrLabelWithAFormerSlugIsSentAsRenamed(t *testing.T) {
	for _, entityType := range []string{catalogm.PageRefreshEntityArtist, catalogm.PageRefreshEntityLabel} {
		t.Run(entityType, func(t *testing.T) {
			change := changeOf(
				fact(1, entityType, 1, "old-name"),
				fact(2, entityType, 1, ""),
			)
			assert.Equal(t, []entry{
				{Type: entityType, Slug: "new-name", Renamed: true},
				{Type: entityType, Slug: "old-name", Renamed: true},
			}, entriesFor(change, "new-name"))
		})
	}
}

func TestEntriesFor_DeletedArtistOrLabelSendsItsFormerSlugAsRenamed(t *testing.T) {
	for _, entityType := range []string{catalogm.PageRefreshEntityArtist, catalogm.PageRefreshEntityLabel} {
		t.Run(entityType, func(t *testing.T) {
			change := changeOf(fact(1, entityType, 1, "gone-name"))
			assert.Equal(t, []entry{{Type: entityType, Slug: "gone-name", Renamed: true}}, entriesFor(change, ""))
		})
	}
}

// A credit or label-link write records an artist or label fact with no former
// slug. It refreshes that entity's own pages only.
func TestEntriesFor_ArtistOrLabelWithoutAFormerSlugIsAPlainEntry(t *testing.T) {
	for _, entityType := range []string{catalogm.PageRefreshEntityArtist, catalogm.PageRefreshEntityLabel} {
		t.Run(entityType, func(t *testing.T) {
			change := changeOf(fact(1, entityType, 1, ""), fact(2, entityType, 1, ""))
			assert.Equal(t, []entry{{Type: entityType, Slug: "a-name"}}, entriesFor(change, "a-name"))
		})
	}
}

// KNOWN GAP, pinned on purpose. A name change that keeps the slug (a change of
// letter case, accents or punctuation that slugifies the same, a rename that
// asks to keep the slug, or raw SQL) records a fact with no former slug, the
// same row a credit write records. The queue does not say which it was, so it
// is sent as a plain entry and the pages that embed the name are not
// refreshed. Closing the gap means the queue records that a fact is a rename;
// change this test when that lands.
func TestEntriesFor_KnownGap_NameChangeThatKeepsTheSlugIsAPlainEntry(t *testing.T) {
	change := changeOf(fact(1, catalogm.PageRefreshEntityArtist, 1, ""))
	got := entriesFor(change, "the-band")
	assert.Equal(t, []entry{{Type: "artist", Slug: "the-band", Renamed: false}}, got)
}

func TestEntriesFor_NoUsableSlugYieldsNoEntry(t *testing.T) {
	for name, current := range map[string]string{
		"no row":         "",
		"uppercase":      "The-Band",
		"leading hyphen": "-band",
		"double hyphen":  "the--band",
		"a slash":        "the/band",
		"too long":       strings.Repeat("a", maxSlugLength+1),
	} {
		t.Run(name, func(t *testing.T) {
			change := changeOf(fact(1, catalogm.PageRefreshEntityArtist, 1, ""))
			assert.Empty(t, entriesFor(change, current))
		})
	}
}

func TestEntriesFor_SkipsUnusableAndDuplicateSlugsButKeepsTheRest(t *testing.T) {
	change := changeOf(
		fact(1, catalogm.PageRefreshEntityRelease, 1, "Bad Slug"),
		fact(2, catalogm.PageRefreshEntityRelease, 1, "same-slug"),
		fact(3, catalogm.PageRefreshEntityRelease, 1, "older-slug"),
	)
	assert.Equal(t, []entry{
		{Type: "release", Slug: "same-slug"},
		{Type: "release", Slug: "older-slug"},
	}, entriesFor(change, "same-slug"), "a former slug equal to the current one is sent once")

	assert.Equal(t, []entry{{Type: "release", Slug: strings.Repeat("a", maxSlugLength)}},
		entriesFor(changeOf(fact(1, catalogm.PageRefreshEntityRelease, 1, "")), strings.Repeat("a", maxSlugLength)),
		"a slug at the receiver's length limit is sent")
}
