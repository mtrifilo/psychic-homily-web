package engagement

import (
	"maps"
	"slices"
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

func TestParameterEnumTagsMatchAcceptedValues(t *testing.T) {
	followable := slices.Collect(maps.Keys(validFollowEntityTypes))
	for _, request := range []any{FollowRequest{}, UnfollowRequest{}, GetFollowersRequest{}, GetFollowersListRequest{}} {
		testhelpers.AssertEnumTag(t, request, "EntityType", followable)
	}

	listable := append(slices.Collect(maps.Values(validFollowEntityTypes)), string(engagementm.BookmarkEntityScene), "all")
	testhelpers.AssertEnumTag(t, GetMyFollowingRequest{}, "Type", listable)

	// The follow service refuses alert settings for every other followable type.
	var alertable []string
	for plural, singular := range validFollowEntityTypes {
		switch engagementm.BookmarkEntityType(singular) {
		case engagementm.BookmarkEntityArtist, engagementm.BookmarkEntityVenue:
			alertable = append(alertable, plural)
		}
	}
	testhelpers.AssertEnumTag(t, FollowAlertsRequest{}, "EntityType", alertable)
	testhelpers.AssertEnumTag(t, UpdateFollowAlertsRequest{}, "EntityType", alertable)

	var commentable []string
	for entityType := range engagementm.ValidCommentEntityTypes {
		commentable = append(commentable, string(entityType))
	}
	testhelpers.AssertEnumTag(t, UnsubscribeRequest{}, "EntityType", commentable)
}
