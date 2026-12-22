package catalog

import (
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services/contracts"
)

func newLabelCatalogTestAPI(t *testing.T, service *testhelpers.MockLabelService) humatest.TestAPI {
	_, api := humatest.New(t)
	h := NewLabelHandler(service, nil, nil)
	huma.Get(api, "/labels/{label_id}/releases", h.GetLabelCatalogHandler)
	return api
}

func TestGetLabelCatalogHTTP_PassesPageToService(t *testing.T) {
	var got contracts.LabelCatalogPage
	service := &testhelpers.MockLabelService{
		GetLabelCatalogFn: func(labelID uint, page contracts.LabelCatalogPage) ([]*contracts.LabelReleaseResponse, int64, error) {
			got = page
			return []*contracts.LabelReleaseResponse{}, 42, nil
		},
	}
	api := newLabelCatalogTestAPI(t, service)

	resp := api.Get("/labels/7/releases?limit=10&offset=20")
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	assert.Equal(t, contracts.LabelCatalogPage{Limit: 10, Offset: 20}, got)
	assert.JSONEq(t, `{"releases":[],"count":0,"total":42}`, resp.Body.String())
}

func TestGetLabelCatalogHTTP_NoLimitAsksForWholeCatalog(t *testing.T) {
	got := contracts.LabelCatalogPage{Limit: -1}
	service := &testhelpers.MockLabelService{
		GetLabelCatalogFn: func(labelID uint, page contracts.LabelCatalogPage) ([]*contracts.LabelReleaseResponse, int64, error) {
			got = page
			return []*contracts.LabelReleaseResponse{}, 0, nil
		},
	}
	api := newLabelCatalogTestAPI(t, service)

	resp := api.Get("/labels/7/releases")
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	assert.Equal(t, contracts.LabelCatalogPage{}, got)
}

func TestGetLabelCatalogHTTP_RejectsOutOfRangePaging(t *testing.T) {
	service := &testhelpers.MockLabelService{
		GetLabelCatalogFn: func(uint, contracts.LabelCatalogPage) ([]*contracts.LabelReleaseResponse, int64, error) {
			t.Fatal("the service must not be called for a rejected request")
			return nil, 0, nil
		},
	}
	api := newLabelCatalogTestAPI(t, service)

	for _, query := range []string{"limit=101", "limit=0", "offset=-1"} {
		resp := api.Get("/labels/7/releases?" + query)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, query)
	}
}
