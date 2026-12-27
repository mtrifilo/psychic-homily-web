package pipeline

import (
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

func TestParameterEnumTagsMatchAcceptedValues(t *testing.T) {
	testhelpers.AssertEnumTag(t, GetStreamingWorklistRequest{}, "Status", []string{
		string(catalogm.StreamingDiscoveryStatusUnreviewed),
		string(catalogm.StreamingDiscoveryStatusCandidatesPending),
	})
}
