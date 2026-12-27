package admin

import (
	"maps"
	"slices"
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	adminm "psychic-homily-backend/internal/models/admin"
)

func TestParameterEnumTagsMatchAcceptedValues(t *testing.T) {
	testhelpers.AssertEnumTag(t, AdminGetEntityPendingEditsRequest{}, "EntityType", adminm.ValidPendingEditEntityTypes())
	testhelpers.AssertEnumTag(t, GetEntityHistoryRequest{}, "EntityType", slices.Collect(maps.Keys(validEntityTypes)))
}
