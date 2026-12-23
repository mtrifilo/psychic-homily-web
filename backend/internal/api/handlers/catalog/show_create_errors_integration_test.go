package catalog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/api/middleware"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	servicesshared "psychic-homily-backend/internal/services/shared"
)

// createErrorsAPI serves the create and update routes over the real services,
// schema validation included, as user.
func (s *ShowHandlerIntegrationSuite) createErrorsAPI(user *authm.User) humatest.TestAPI {
	shows := NewShowHandler(s.deps.ShowService, s.deps.ShowService, s.deps.ShowService, s.deps.SavedShowService,
		s.deps.DiscordService, nil, nil, servicesshared.NewShowVisibilityService(s.deps.DB))
	venues := NewVenueHandler(s.deps.VenueService, nil, nil, nil)
	artists := NewArtistHandler(s.deps.ArtistService, nil, nil, nil)

	_, api := humatest.New(s.T())
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		next(huma.WithValue(ctx, middleware.UserContextKey, user))
	})
	huma.Post(api, "/shows", shows.CreateShowHandler)
	huma.Put(api, "/shows/{show_id}", shows.UpdateShowHandler)
	huma.Post(api, "/admin/venues", venues.AdminCreateVenueHandler)
	huma.Put(api, "/venues/{venue_id}", venues.UpdateVenueHandler)
	huma.Post(api, "/admin/artists", artists.AdminCreateArtistHandler)
	huma.Patch(api, "/admin/artists/{artist_id}", artists.AdminUpdateArtistHandler)
	return api
}

func showBody(eventDate time.Time, state, venueState string, artists ...string) map[string]any {
	bill := make([]map[string]any, len(artists))
	for i, name := range artists {
		bill[i] = map[string]any{"name": name}
	}
	return map[string]any{
		"event_date": eventDate.Format(time.RFC3339),
		"city":       "Phoenix",
		"state":      state,
		"venues":     []map[string]any{{"name": "Create Errors Room", "city": "Phoenix", "state": venueState}},
		"artists":    bill,
	}
}

func (s *ShowHandlerIntegrationSuite) requireNoDriverText(body string) {
	for _, leaked := range []string{"SQLSTATE", "_uniq", "duplicate key", "character varying"} {
		s.NotContains(body, leaked)
	}
}

func (s *ShowHandlerIntegrationSuite) TestOverLongFieldsAreRefusedNamingTheField() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	api := s.createErrorsAPI(admin)
	date := time.Now().UTC().AddDate(0, 0, 14)
	long := strings.Repeat("x", 11)
	longURL := "https://example.com/" + strings.Repeat("a", 236)
	s.Require().Len(longURL, 256)

	cases := []struct {
		name, method, path string
		body               map[string]any
		location, limit    string
	}{
		{"show create", http.MethodPost, "/shows", showBody(date, long, "AZ", "Act"), "body.state", "10"},
		{"show create venue", http.MethodPost, "/shows", showBody(date, "AZ", long, "Act"), "body.venues[0].state", "10"},
		{"show update", http.MethodPut, "/shows/1", map[string]any{"state": long}, "body.state", "10"},
		{"venue create", http.MethodPost, "/admin/venues", map[string]any{"name": "V", "city": "C", "state": long}, "body.state", "10"},
		{"venue update", http.MethodPut, "/venues/1", map[string]any{"state": long}, "body.state", "10"},
		{"venue create website", http.MethodPost, "/admin/venues", map[string]any{"name": "V", "city": "C", "state": "AZ", "website": longURL}, "body.website", "255"},
		{"venue update website", http.MethodPut, "/venues/1", map[string]any{"website": longURL}, "body.website", "255"},
		{"artist create", http.MethodPost, "/admin/artists", map[string]any{"name": "A", "state": long}, "body.state", "10"},
		{"artist update", http.MethodPatch, "/admin/artists/1", map[string]any{"state": long}, "body.state", "10"},
		{"artist create website", http.MethodPost, "/admin/artists", map[string]any{"name": "A", "website": longURL}, "body.website", "255"},
		{"artist update website", http.MethodPatch, "/admin/artists/1", map[string]any{"website": longURL}, "body.website", "255"},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			resp := api.Do(tc.method, tc.path, tc.body)

			s.Require().Equal(http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
			var model huma.ErrorModel
			s.Require().NoError(json.Unmarshal(resp.Body.Bytes(), &model))
			s.Require().Len(model.Errors, 1, resp.Body.String())
			s.Equal(tc.location, model.Errors[0].Location)
			s.Contains(model.Errors[0].Message, tc.limit)
			s.requireNoDriverText(resp.Body.String())
		})
	}
	s.Zero(s.showCount())
}

// The limit is inclusive and counts characters, as VARCHAR does.
func (s *ShowHandlerIntegrationSuite) TestStateAtTheLimitIsAccepted() {
	api := s.createErrorsAPI(testhelpers.CreateAdminUser(s.deps.DB))
	state := strings.Repeat("é", 10)

	resp := api.Post("/shows", showBody(time.Now().UTC().AddDate(0, 0, 14), state, state, "Limit Act"))

	s.Require().Equal(http.StatusOK, resp.Code, resp.Body.String())
}

// Each request body's maxLength is held to the column it is written to, read
// from the migrated database.
func (s *ShowHandlerIntegrationSuite) TestLocationAndSocialLimitsMatchTheColumns() {
	socials := []string{"instagram", "facebook", "twitter", "youtube", "spotify", "soundcloud", "bandcamp", "website"}
	cases := []struct {
		name, table string
		body        reflect.Type
		fields      []string
	}{
		{"CreateShowRequestBody", "shows", reflect.TypeOf(CreateShowRequestBody{}), []string{"state"}},
		{"UpdateShowRequest", "shows", reflect.TypeOf(UpdateShowRequest{}.Body), []string{"state"}},
		{"Venue", "venues", reflect.TypeOf(Venue{}), []string{"state"}},
		{"AdminCreateVenueRequest", "venues", reflect.TypeOf(AdminCreateVenueRequest{}.Body), append([]string{"state"}, socials...)},
		{"UpdateVenueRequest", "venues", reflect.TypeOf(UpdateVenueRequest{}.Body), append([]string{"state"}, socials...)},
		{"AdminCreateArtistRequest", "artists", reflect.TypeOf(AdminCreateArtistRequest{}.Body), append([]string{"state"}, socials...)},
		{"AdminUpdateArtistRequest", "artists", reflect.TypeOf(AdminUpdateArtistRequest{}.Body), append([]string{"state"}, socials...)},
	}
	for _, tc := range cases {
		for _, field := range tc.fields {
			tag, found := jsonFieldTag(tc.body, field)
			s.Require().True(found, "%s has no %q field", tc.name, field)
			var width int
			s.Require().NoError(s.deps.DB.Raw(
				`SELECT character_maximum_length FROM information_schema.columns
				 WHERE table_schema = 'public' AND table_name = ? AND column_name = ?`, tc.table, field,
			).Scan(&width).Error)
			s.Equal(strconv.Itoa(width), tag.Get("maxLength"), "%s.%s against %s.%s", tc.name, field, tc.table, field)
		}
	}
}

// The existing show's id is given only to a viewer who may open that show. The
// sentence and the code are the same for everyone.
func (s *ShowHandlerIntegrationSuite) TestDuplicateCreateNamesTheExistingShowOnlyToAViewerWhoMaySeeIt() {
	owner := testhelpers.CreateTestUser(s.deps.DB)
	stranger := testhelpers.CreateTestUser(s.deps.DB)
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	body := showBody(time.Now().UTC().AddDate(0, 0, 14), "AZ", "AZ", "Duplicate Act")

	created := s.createErrorsAPI(owner).Post("/shows", body)
	s.Require().Equal(http.StatusOK, created.Code, created.Body.String())
	var existing struct {
		ID uint `json:"id"`
	}
	s.Require().NoError(json.Unmarshal(created.Body.Bytes(), &existing))

	cases := []struct {
		status    catalogm.ShowStatus
		viewer    *authm.User
		wantNamed bool
	}{
		{catalogm.ShowStatusApproved, stranger, true},
		{catalogm.ShowStatusPrivate, stranger, false},
		{catalogm.ShowStatusPending, stranger, false},
		{catalogm.ShowStatusRejected, stranger, false},
		{catalogm.ShowStatusPrivate, owner, true},
		{catalogm.ShowStatusPrivate, admin, true},
	}
	for _, tc := range cases {
		s.Run(fmt.Sprintf("%s to user %d", tc.status, tc.viewer.ID), func() {
			s.Require().NoError(s.deps.DB.Model(&catalogm.Show{}).
				Where("id = ?", existing.ID).Update("status", tc.status).Error)

			resp := s.createErrorsAPI(tc.viewer).Post("/shows", body)

			s.Require().Equal(http.StatusUnprocessableEntity, resp.Code)
			var model huma.ErrorModel
			s.Require().NoError(json.Unmarshal(resp.Body.Bytes(), &model))
			s.Equal("A show with this artist at this venue and time already exists", model.Detail)
			want := map[string]any{"code": "SHOW_DUPLICATE"}
			if tc.wantNamed {
				want["existing_show_id"] = float64(existing.ID)
			}
			s.Require().Len(model.Errors, 1)
			s.Equal(want, model.Errors[0].Value)
			s.requireNoDriverText(resp.Body.String())
		})
	}
	s.EqualValues(1, s.showCount())
}

// A duplicate only the database key catches answers with the same code and
// names neither the constraint nor a show.
func (s *ShowHandlerIntegrationSuite) TestDuplicateCreateRefusedByTheDedupKey() {
	api := s.createErrorsAPI(testhelpers.CreateAdminUser(s.deps.DB))
	date := time.Now().UTC().AddDate(0, 0, 14)
	first := api.Post("/shows", showBody(date, "AZ", "AZ", "Key Act A", "Shared Support"))
	s.Require().Equal(http.StatusOK, first.Code, first.Body.String())

	resp := api.Post("/shows", showBody(date, "AZ", "AZ", "Key Act B", "Shared Support"))

	s.Require().Equal(http.StatusUnprocessableEntity, resp.Code)
	var model huma.ErrorModel
	s.Require().NoError(json.Unmarshal(resp.Body.Bytes(), &model))
	s.Require().Len(model.Errors, 1)
	s.Equal(map[string]any{"code": "SHOW_DUPLICATE"}, model.Errors[0].Value)
	s.requireNoDriverText(resp.Body.String())
}
