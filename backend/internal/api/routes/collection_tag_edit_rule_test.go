package routes

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// The two routes that add a tag to a collection accept and refuse the same
// callers, with one exception: an admin passes on the polymorphic route and not
// on the collection's own. A refusal adds nothing and mints no tag.
func TestCollectionTagAddRoutesShareOneEditRule(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	sc := services.NewServiceContainer(td.DB, cfg)
	router := chi.NewRouter()
	SetupRoutes(router, sc, cfg)

	creator := testhelpers.CreateUserWithTier(td.DB, "trusted_contributor")
	// Above the tag-creation tier, so only the edit rule can refuse them.
	stranger := testhelpers.CreateUserWithTier(td.DB, "trusted_contributor")
	tokens := map[string]string{
		"creator":  mintToken(t, sc, creator),
		"stranger": mintToken(t, sc, stranger),
		"admin":    mintToken(t, sc, testhelpers.CreateAdminUser(td.DB)),
	}

	type fixture struct {
		id   uint
		slug string
	}
	seed := func(slug string, public, collaborative bool) fixture {
		c := testhelpers.CreateCollection(t, td.DB, creator.ID, slug, slug, public)
		if err := td.DB.Model(c).Update("collaborative", collaborative).Error; err != nil {
			t.Fatalf("set collaborative on %q: %v", slug, err)
		}
		return fixture{id: c.ID, slug: slug}
	}
	collections := map[string]fixture{
		"solo":          seed("solo", true, false),
		"collaborative": seed("collaborative", true, true),
		"private":       seed("private", false, true),
	}

	const (
		ok        = http.StatusOK
		noContent = http.StatusNoContent
		forbidden = http.StatusForbidden
		missing   = http.StatusNotFound
	)
	for i, tc := range []struct {
		collection, caller string
		entityRoute        int
		collectionRoute    int
	}{
		{"solo", "creator", noContent, ok},
		{"solo", "stranger", forbidden, forbidden},
		{"solo", "admin", noContent, forbidden},
		{"collaborative", "creator", noContent, ok},
		{"collaborative", "stranger", noContent, ok},
		{"private", "creator", noContent, ok},
		{"private", "stranger", missing, missing},
		{"private", "admin", missing, missing},
	} {
		target := collections[tc.collection]
		for _, route := range []struct {
			name, path string
			want       int
		}{
			{"entity", fmt.Sprintf("/entities/collection/%d/tags", target.id), tc.entityRoute},
			{"collection", "/collections/" + target.slug + "/tags", tc.collectionRoute},
		} {
			t.Run(tc.collection+"/"+tc.caller+"/"+route.name, func(t *testing.T) {
				tagName := fmt.Sprintf("edit-rule-%d-%s", i, route.name)
				code, body := doRequest(t, router, http.MethodPost, route.path, tokens[tc.caller],
					[]byte(fmt.Sprintf(`{"tag_name":%q}`, tagName)))
				if code != route.want {
					t.Fatalf("status = %d, want %d; body: %s", code, route.want, body)
				}
				if code == forbidden && !strings.Contains(string(body), "Access denied for collection 'solo'") {
					t.Errorf("the refusal is not the collection route's: %s", body)
				}

				want := int64(0)
				if code < http.StatusBadRequest {
					want = 1
				}
				var applied, minted int64
				td.DB.Table("entity_tags").Joins("JOIN tags ON tags.id = entity_tags.tag_id").
					Where("tags.name = ? AND entity_type = 'collection' AND entity_id = ?", tagName, target.id).Count(&applied)
				td.DB.Table("tags").Where("name = ?", tagName).Count(&minted)
				if applied != want || minted != want {
					t.Errorf("applied %d and minted %d tags, want %d of each", applied, minted, want)
				}
			})
		}
	}
}
