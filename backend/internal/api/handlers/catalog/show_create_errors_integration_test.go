package catalog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
		s.deps.DiscordService, nil, nil, servicesshared.NewShowVisibilityService(s.deps.DB), nil)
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

// A caller who may not see the existing show gets the answer any other failed
// create gets, so the refusal does not say that a hidden show exists.
func (s *ShowHandlerIntegrationSuite) TestDuplicateCreateIsNamedOnlyToAViewerWhoMaySeeTheShow() {
	owner := testhelpers.CreateTestUser(s.deps.DB)
	stranger := testhelpers.CreateTestUser(s.deps.DB)
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	date := time.Now().UTC().AddDate(0, 0, 14)
	body := showBody(date, "AZ", "AZ", "Duplicate Act")

	created := s.createErrorsAPI(owner).Post("/shows", body)
	s.Require().Equal(http.StatusOK, created.Code, created.Body.String())
	var existing struct {
		ID uint `json:"id"`
	}
	s.Require().NoError(json.Unmarshal(created.Body.Bytes(), &existing))

	cases := []struct {
		status   catalogm.ShowStatus
		viewer   *authm.User
		wantTold bool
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

			if !tc.wantTold {
				// A bill that fails for its own reason, at a time with no show.
				other := s.createErrorsAPI(tc.viewer).Post("/shows",
					showBody(date.AddDate(0, 0, 1), "AZ", "AZ", "Duplicate Act", "Duplicate Act"))
				s.Equal(other.Code, resp.Code)
				s.Equal(other.Body.String(), resp.Body.String())
				s.Contains(resp.Body.String(), "SHOW_CREATE_FAILED")
				return
			}
			model := s.requireOneError(resp)
			s.Equal("A show with this artist at this venue and time already exists", model.Detail)
			s.Equal(map[string]any{"code": "SHOW_DUPLICATE", "existing_show_id": float64(existing.ID)}, model.Errors[0].Value)
		})
	}
	s.EqualValues(1, s.showCount())
}

// A duplicate that only the database key catches follows the same rule.
func (s *ShowHandlerIntegrationSuite) TestDuplicateCreateRefusedByTheDedupKey() {
	stranger := s.createErrorsAPI(testhelpers.CreateTestUser(s.deps.DB))
	date := time.Now().UTC().AddDate(0, 0, 14)
	first := s.createErrorsAPI(testhelpers.CreateAdminUser(s.deps.DB)).
		Post("/shows", showBody(date, "AZ", "AZ", "Key Act A", "Shared Support"))
	s.Require().Equal(http.StatusOK, first.Code, first.Body.String())
	repeat := showBody(date, "AZ", "AZ", "Key Act B", "Shared Support")

	public := s.requireOneError(stranger.Post("/shows", repeat))
	s.Require().NoError(s.deps.DB.Model(&catalogm.Show{}).Where("1 = 1").Update("status", catalogm.ShowStatusPrivate).Error)
	hidden := s.requireOneError(stranger.Post("/shows", repeat))

	value, _ := public.Errors[0].Value.(map[string]any)
	s.Equal("SHOW_DUPLICATE", value["code"])
	s.NotZero(value["existing_show_id"])
	s.Equal(map[string]any{"code": "SHOW_CREATE_FAILED"}, hidden.Errors[0].Value)
}

// requireOneError decodes a 422 that carries one structured error and no driver
// text.
func (s *ShowHandlerIntegrationSuite) requireOneError(resp *httptest.ResponseRecorder) huma.ErrorModel {
	s.Require().Equal(http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
	s.requireNoDriverText(resp.Body.String())
	var model huma.ErrorModel
	s.Require().NoError(json.Unmarshal(resp.Body.Bytes(), &model))
	s.Require().Len(model.Errors, 1)
	return model
}
