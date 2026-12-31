package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services/contracts"
)

// A failed read answers 500 without the service error's text, which can carry
// SQL, because the route is anonymous.
func TestListLabelsHandler_FailureDoesNotPublishTheError(t *testing.T) {
	h := NewLabelHandler(&testhelpers.MockLabelService{
		ListLabelsFn: func(map[string]interface{}, contracts.LabelListPage) ([]*contracts.LabelListResponse, int64, error) {
			return nil, 0, errors.New("ERROR: canceling statement (SQLSTATE 57014)")
		},
	}, nil, nil)

	_, err := h.ListLabelsHandler(context.Background(), &ListLabelsRequest{})

	var status huma.StatusError
	require.ErrorAs(t, err, &status)
	require.Equal(t, 500, status.GetStatus())
	body, marshalErr := json.Marshal(status)
	require.NoError(t, marshalErr)
	require.Contains(t, string(body), "Failed to fetch labels")
	require.NotContains(t, string(body), "SQLSTATE")
}
