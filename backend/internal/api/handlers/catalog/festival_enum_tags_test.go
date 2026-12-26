package catalog

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The enum struct tags feed the OpenAPI spec (and so frontend/types/api.d.ts),
// while the service validates against the model constants. A tag cannot
// reference a constant, so this keeps the two lists from drifting apart.
func TestFestivalEnumTagsMatchModel(t *testing.T) {
	tiers := make([]string, len(catalogm.BillingTiers))
	for i, tier := range catalogm.BillingTiers {
		tiers[i] = string(tier)
	}
	wantTiers := strings.Join(tiers, ",")
	orders := make([]string, len(catalogm.FestivalLineupOrders))
	for i, order := range catalogm.FestivalLineupOrders {
		orders[i] = string(order)
	}
	wantOrders := strings.Join(orders, ",")

	cases := []struct {
		name  string
		body  any
		field string
		want  string
	}{
		{"add artist billing_tier", AddFestivalArtistHandlerRequest{}.Body, "BillingTier", wantTiers},
		{"update artist billing_tier", UpdateLineupEntryRequest{}.Body, "BillingTier", wantTiers},
		{"create festival lineup_order", CreateFestivalRequest{}.Body, "LineupOrder", wantOrders},
		{"update festival lineup_order", UpdateFestivalRequest{}.Body, "LineupOrder", wantOrders},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			field, ok := reflect.TypeOf(tc.body).FieldByName(tc.field)
			require.True(t, ok, "field %s missing", tc.field)
			assert.Equal(t, tc.want, field.Tag.Get("enum"))
		})
	}
}
