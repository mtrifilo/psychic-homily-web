package catalog

import (
	"encoding/json"
	"time"

	"github.com/lib/pq"

	adminm "psychic-homily-backend/internal/models/admin"
	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/testutil"
)

// The people side of a tag merge: who follows the tags, and which notification
// filters name them.

func (s *TagMergeIntegrationSuite) follow(userID uint, entityType engagementm.BookmarkEntityType, entityID uint) uint {
	row := engagementm.UserBookmark{
		UserID: userID, EntityType: entityType, EntityID: entityID,
		Action: engagementm.BookmarkActionFollow, CreatedAt: time.Now().UTC(),
	}
	s.Require().NoError(s.db.Create(&row).Error)
	return row.ID
}

func (s *TagMergeIntegrationSuite) createFilter(userID uint, name string, include, exclude pq.Int64Array) uint {
	now := time.Now().UTC()
	filter := notificationm.NotificationFilter{
		UserID: userID, Name: name, Source: notificationm.FilterSourceUser, IsActive: true,
		TagIDs: include, ExcludeTagIDs: exclude, CreatedAt: now, UpdatedAt: now,
	}
	s.Require().NoError(s.db.Create(&filter).Error)
	return filter.ID
}

func (s *TagMergeIntegrationSuite) filterByID(id uint) notificationm.NotificationFilter {
	var filter notificationm.NotificationFilter
	s.Require().NoError(s.db.First(&filter, id).Error)
	return filter
}

func (s *TagMergeIntegrationSuite) followRows() []engagementm.UserBookmark {
	var rows []engagementm.UserBookmark
	s.Require().NoError(s.db.Order("id").Find(&rows).Error)
	return rows
}

func (s *TagMergeIntegrationSuite) TestMerge_FollowersFollowTheKeptTag() {
	source, target := s.createTag("shoe-gaze"), s.createTag("shoegaze")
	onlySource, both, onlyTarget := s.createUser("only-source"), s.createUser("both"), s.createUser("only-target")
	second := s.createUser("second-only-source")

	moved := s.follow(onlySource.ID, engagementm.BookmarkEntityTag, source.ID)
	alsoMoved := s.follow(second.ID, engagementm.BookmarkEntityTag, source.ID)
	s.follow(both.ID, engagementm.BookmarkEntityTag, source.ID)
	kept := s.follow(both.ID, engagementm.BookmarkEntityTag, target.ID)
	untouched := s.follow(onlyTarget.ID, engagementm.BookmarkEntityTag, target.ID)
	// An artist that happens to have the merged tag's id.
	artistFollow := s.follow(both.ID, engagementm.BookmarkEntityArtist, source.ID)

	_, err := s.tagService.MergeTags(source.ID, target.ID, onlySource.ID)
	s.Require().NoError(err)

	got := map[uint]uint{}
	for _, row := range s.followRows() {
		got[row.ID] = row.EntityID
	}
	s.Equal(map[uint]uint{
		moved: target.ID, alsoMoved: target.ID, kept: target.ID, untouched: target.ID, artistFollow: source.ID,
	}, got, "one follow of the kept tag each, and the artist follow is not a tag's")

	var meta struct {
		MovedFollows   int64 `json:"moved_follows"`
		SkippedFollows int64 `json:"skipped_follows"`
	}
	s.readMergeAudit(target.ID, &meta)
	s.Equal(int64(2), meta.MovedFollows)
	s.Equal(int64(1), meta.SkippedFollows)
}

// readMergeAudit waits for the audit entry, which is written after the merge
// returns, and decodes its metadata into meta.
func (s *TagMergeIntegrationSuite) readMergeAudit(targetID uint, meta any) {
	var log adminm.AuditLog
	s.Require().Eventually(func() bool {
		return s.db.Where("action = ? AND entity_id = ?", AuditActionMergeTags, targetID).First(&log).Error == nil
	}, 2*time.Second, 25*time.Millisecond)
	s.Require().NoError(json.Unmarshal(*log.Metadata, meta))
}

func (s *TagMergeIntegrationSuite) TestMerge_FiltersNameTheKeptTag() {
	source, target, other := s.createTag("shoe-gaze"), s.createTag("shoegaze"), s.createTag("punk")
	user := s.createUser("filters")
	src, tgt, oth := int64(source.ID), int64(target.ID), int64(other.ID)
	type ids = pq.Int64Array

	cases := []struct {
		name                     string
		include, exclude         ids
		wantInclude, wantExclude ids
		unresolved               bool
	}{
		{name: "includes merged", include: ids{src}, wantInclude: ids{tgt}},
		{name: "includes kept", include: ids{tgt}, wantInclude: ids{tgt}},
		{name: "includes both", include: ids{oth, src, tgt}, wantInclude: ids{oth, tgt}},
		{name: "excludes merged", exclude: ids{src}, wantExclude: ids{tgt}},
		{name: "excludes kept", exclude: ids{tgt}, wantExclude: ids{tgt}},
		{name: "excludes both", exclude: ids{tgt, oth, src}, wantExclude: ids{tgt, oth}},
		{name: "keeps its other tags", include: ids{src}, exclude: ids{oth}, wantInclude: ids{tgt}, wantExclude: ids{oth}},
		{name: "merged on both sides already", include: ids{src}, exclude: ids{src}, wantInclude: ids{tgt}, wantExclude: ids{tgt}},
		{name: "names neither", include: ids{oth}, wantInclude: ids{oth}},
		{
			name: "includes merged, excludes kept", unresolved: true,
			include: ids{oth, src}, exclude: ids{tgt}, wantInclude: ids{oth, src}, wantExclude: ids{tgt},
		},
		{
			name: "includes kept, excludes merged", unresolved: true,
			include: ids{tgt}, exclude: ids{src}, wantInclude: ids{tgt}, wantExclude: ids{src},
		},
	}
	filterIDs := make([]uint, len(cases))
	unresolved := []uint{}
	for i, tc := range cases {
		filterIDs[i] = s.createFilter(user.ID, tc.name, tc.include, tc.exclude)
		if tc.unresolved {
			unresolved = append(unresolved, filterIDs[i])
		}
	}

	_, err := s.tagService.MergeTags(source.ID, target.ID, user.ID)
	s.Require().NoError(err)

	for i, tc := range cases {
		got := s.filterByID(filterIDs[i])
		// A nil want is a NULL column: "any". An empty array would match nothing.
		s.Equal(tc.wantInclude, got.TagIDs, "%s: tag_ids", tc.name)
		s.Equal(tc.wantExclude, got.ExcludeTagIDs, "%s: exclude_tag_ids", tc.name)
	}

	var meta struct {
		UpdatedFilters      int64  `json:"updated_filters"`
		UnresolvedFilterIDs []uint `json:"unresolved_filter_ids"`
	}
	s.readMergeAudit(target.ID, &meta)
	s.Equal(int64(6), meta.UpdatedFilters)
	s.Equal(unresolved, meta.UnresolvedFilterIDs)
}

// The merge writes the kept tag's row last, after the follows and filters have
// moved and the merged tag is deleted.
func (s *TagMergeIntegrationSuite) TestMerge_FailurePartWayLeavesFollowsAndFilters() {
	source, target := s.createTag("shoe-gaze"), s.createTag("shoegaze")
	user := s.createUser("rollback")
	s.follow(user.ID, engagementm.BookmarkEntityTag, source.ID)
	s.follow(user.ID, engagementm.BookmarkEntityTag, target.ID)
	filterID := s.createFilter(user.ID, "both",
		pq.Int64Array{int64(source.ID), int64(target.ID)}, nil)
	followsBefore, filterBefore := s.followRows(), s.filterByID(filterID)

	testutil.FailUpdates(s.T(), s.db, "tags")
	_, err := s.tagService.MergeTags(source.ID, target.ID, user.ID)
	s.Require().ErrorContains(err, testutil.FailedUpdateMessage)

	s.Equal(followsBefore, s.followRows())
	s.Equal(filterBefore, s.filterByID(filterID))
	for _, tag := range []uint{source.ID, target.ID} {
		found, err := s.tagService.GetTag(tag)
		s.Require().NoError(err)
		s.Require().NotNil(found)
		s.Empty(found.Aliases)
	}
}

// A tag that took another tag's former name, merged with that tag, must not end
// up as its own alias.
func (s *TagMergeIntegrationSuite) TestMerge_SourceAliasSpelledLikeTheTargetIsDropped() {
	source := s.createTag("shoegaze")
	renamed := "dream pop"
	_, err := s.tagService.UpdateTag(source.ID, &renamed, nil, nil, nil, nil, noTagLinks)
	s.Require().NoError(err)
	target := s.createTag("Shoegaze")

	_, err = s.tagService.MergeTags(source.ID, target.ID, 0)
	s.Require().NoError(err)

	aliases, err := s.tagService.ListAliases(target.ID)
	s.Require().NoError(err)
	s.Require().Len(aliases, 1)
	s.Equal("dream pop", aliases[0].Alias)
}

// The merge has to decide what happens to every column that holds only tag ids.
// A foreign key that CASCADES loses its rows with no error, and a bare id column
// keeps a dead id with no error. References by entity_type are not covered here;
// see tagEntityRefs.
func (s *TagMergeIntegrationSuite) TestTagIDColumnsAreAllAccountedFor() {
	var constrained, unconstrained []string
	s.Require().NoError(s.db.Raw(`
		SELECT c.conrelid::regclass || '.' || a.attname
		  FROM pg_constraint c
		  JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		 WHERE c.contype = 'f' AND c.confrelid = 'tags'::regclass`).Scan(&constrained).Error)
	s.ElementsMatch(tagFKColumns, constrained)

	s.Require().NoError(s.db.Raw(`
		SELECT c.table_name || '.' || c.column_name
		  FROM information_schema.columns c
		 WHERE c.table_schema = 'public'
		   AND c.column_name ~ '(^|_)tags?_ids?$'
		   AND NOT EXISTS (
		         SELECT 1
		           FROM pg_constraint fk
		           JOIN pg_attribute a ON a.attrelid = fk.conrelid AND a.attnum = ANY (fk.conkey)
		          WHERE fk.contype = 'f'
		            AND fk.conrelid = to_regclass(quote_ident(c.table_name))
		            AND a.attname = c.column_name
		       )`).Scan(&unconstrained).Error)
	s.ElementsMatch(tagUnconstrainedIDColumns, unconstrained)
}
