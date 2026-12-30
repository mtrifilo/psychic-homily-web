package pagerefresh

import (
	"context"
	"fmt"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// maxAccountPagesPerKind is how many pages of each kind (collections, tags,
// shows) one account fact sends. An account over it keeps its old name on the
// rest until each of those pages reaches the end of its own cache lifetime, an
// hour, and is next visited. The bound keeps one account to at most
// 3*maxAccountPagesPerKind/maxEntriesPerRequest requests, well inside a run.
const maxAccountPagesPerKind = 500

// accountPageQueries select the slugs of the cached pages whose server-rendered
// content names the account @id, for each entry type the receiver knows them
// by. Each query puts the pages most likely to be read first, since a query
// stops at maxAccountPagesPerKind.
//
//   - collection: the person's own, the ones holding an item they added, and
//     the forks of their own, which credit the source's creator.
//   - tag: the ones they created, and the ones they applied, whose page lists
//     its top contributors.
//   - show: the ones they submitted, which carry a byline.
var accountPageQueries = []struct {
	entryType string
	sql       string
}{
	{"collection", `
		SELECT c.slug FROM collections c
		WHERE c.is_public AND (
			c.creator_id = @id
			OR c.id IN (SELECT ci.collection_id FROM collection_items ci WHERE ci.added_by_user_id = @id)
			OR c.forked_from_collection_id IN (SELECT src.id FROM collections src WHERE src.creator_id = @id))
		ORDER BY c.updated_at DESC LIMIT @limit`},
	{"tag", `
		SELECT t.slug FROM tags t
		WHERE t.created_by_user_id = @id
			OR t.id IN (SELECT et.tag_id FROM entity_tags et WHERE et.added_by_user_id = @id)
		ORDER BY t.usage_count DESC, t.id LIMIT @limit`},
	{"show", `
		SELECT s.slug FROM shows s
		WHERE s.submitted_by = @id AND s.status = 'approved' AND s.slug IS NOT NULL
		ORDER BY s.event_date DESC LIMIT @limit`},
}

// accountEntries returns, for every account fact in changes, one entry per
// cached page that names the person. The lookup happens here and not when the
// account changes, so closing an account costs one queued row however much the
// person wrote.
func (s *Sender) accountEntries(ctx context.Context, changes []*entityChange) (map[entityKey][]entry, error) {
	byAccount := make(map[entityKey][]entry)
	for _, change := range changes {
		if change.key.entityType != catalogm.PageRefreshEntityUser {
			continue
		}
		var entries []entry
		for _, pages := range accountPageQueries {
			var slugs []string
			if err := s.db.WithContext(ctx).Raw(pages.sql, map[string]any{
				"id": change.key.id, "limit": maxAccountPagesPerKind,
			}).Scan(&slugs).Error; err != nil {
				return nil, fmt.Errorf("%s pages of account %d: %w", pages.entryType, change.key.id, err)
			}
			if len(slugs) == maxAccountPagesPerKind {
				s.logger.Info("page refresh: account reached the page limit; its other pages wait for their cache lifetime",
					"user_id", change.key.id, "type", pages.entryType, "limit", maxAccountPagesPerKind)
			}
			for _, slug := range slugs {
				if usableSlug(slug) {
					entries = append(entries, entry{Type: pages.entryType, Slug: slug})
				}
			}
		}
		byAccount[change.key] = entries
	}
	return byAccount, nil
}
