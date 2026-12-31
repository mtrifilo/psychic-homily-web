package catalog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
)

// textActShow is the part of a show response these tests read, off the wire.
type textActShow struct {
	ID      uint   `json:"id"`
	Title   string `json:"title"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	TextActs []struct {
		Name     string  `json:"name"`
		Kind     *string `json:"kind"`
		Position int     `json:"position"`

		StatedPosition *int `json:"stated_position"`
	} `json:"text_acts"`
	NightKind *string `json:"night_kind"`

	IsPartyNight bool `json:"is_party_night"`
}

// partyBody is a create body that names no artist at all.
func partyBody(title string) map[string]any {
	body := showBody(time.Now().UTC().AddDate(0, 0, 20), "AZ", "AZ")
	delete(body, "artists")
	body["title"] = title
	return body
}

func (s *ShowHandlerIntegrationSuite) TestTextActs_CreateAndUpdateOverHTTP() {
	api := s.createErrorsAPI(testhelpers.CreateAdminUser(s.deps.DB))
	decode := func(status, code int, body []byte) textActShow {
		s.Require().Equal(status, code, string(body))
		var show textActShow
		s.Require().NoError(json.Unmarshal(body, &show))
		return show
	}

	res := api.Post("/shows", partyBody("Emo Night"))
	party := decode(http.StatusOK, res.Code, res.Body.Bytes())
	s.Contains(res.Body.String(), `"artists":[]`)
	s.Contains(res.Body.String(), `"text_acts":[]`)
	s.Contains(res.Body.String(), `"night_kind":null`)
	s.Contains(res.Body.String(), `"is_party_night":false`)

	body := partyBody("Mixed Bill")
	body["night_kind"] = "dance party"
	body["is_party_night"] = true
	body["artists"] = []map[string]any{{"name": "Band A"}}
	body["text_acts"] = []map[string]any{{"name": "DJ Example", "kind": "DJ set"}, {"name": "Opener", "position": 0}}
	res = api.Post("/shows", body)
	mixed := decode(http.StatusOK, res.Code, res.Body.Bytes())
	s.Require().Len(mixed.TextActs, 2)
	s.Equal("Opener", mixed.TextActs[0].Name)
	s.Equal(0, mixed.TextActs[0].Position)
	s.Nil(mixed.TextActs[0].Kind)
	s.Equal("DJ set", *mixed.TextActs[1].Kind)
	s.Equal(2, mixed.TextActs[1].Position)

	put := func(id uint, body map[string]any) (int, []byte) {
		res := api.Put(fmt.Sprintf("/shows/%d", id), body)
		return res.Code, res.Body.Bytes()
	}

	// A client that knows only artists.
	code, raw := put(mixed.ID, map[string]any{"title": "Renamed", "artists": []map[string]any{{"name": "Band B"}}})
	show := decode(http.StatusOK, code, raw)
	s.Equal(mixed.TextActs, show.TextActs)
	s.Equal("dance party", *show.NightKind)
	s.True(show.IsPartyNight)

	code, raw = put(mixed.ID, map[string]any{"artists": []any{}, "text_acts": nil})
	show = decode(http.StatusOK, code, raw)
	s.Len(show.Artists, 1, "an empty artist list on its own changes nothing")
	s.Len(show.TextActs, 2, "a null list changes nothing")

	code, raw = put(mixed.ID, map[string]any{"artists": []any{}, "text_acts": []map[string]any{{"name": "DJ Example"}}, "night_kind": "", "is_party_night": false})
	show = decode(http.StatusOK, code, raw)
	s.Empty(show.Artists)
	s.Len(show.TextActs, 1)
	s.Nil(show.NightKind)
	s.False(show.IsPartyNight)

	code, raw = put(party.ID, map[string]any{"title": ""})
	s.assertArtistOrTitleRefusal(code, raw)

	res = api.Post("/shows", partyBody("Goth Night"))
	s.Require().Equal(http.StatusOK, res.Code, res.Body.String())
	code, raw = put(party.ID, map[string]any{"title": "goth night"})
	s.Equal(http.StatusUnprocessableEntity, code)
	s.Contains(string(raw), "SHOW_DUPLICATE")
	s.Contains(string(raw), `"detail":"This show is already listed at this venue on this date."`)

	res = api.Post("/shows", partyBody("Emo Night"))
	s.Equal(http.StatusUnprocessableEntity, res.Code)
	s.Contains(res.Body.String(), `"detail":"This show is already listed at this venue on this date."`)
}

// A client that sends each text act back with its stated position leaves the bill
// as it was, and an act nobody placed stays last when an artist joins.
func (s *ShowHandlerIntegrationSuite) TestTextActs_ReadSaveReadKeepsTheBill() {
	api := s.createErrorsAPI(testhelpers.CreateAdminUser(s.deps.DB))
	decode := func(code int, raw []byte) textActShow {
		s.Require().Equal(http.StatusOK, code, string(raw))
		var show textActShow
		s.Require().NoError(json.Unmarshal(raw, &show))
		return show
	}
	unchanged := func(show textActShow) []map[string]any {
		acts := make([]map[string]any, len(show.TextActs))
		for i, act := range show.TextActs {
			acts[i] = map[string]any{"name": act.Name}
			if act.Kind != nil {
				acts[i]["kind"] = *act.Kind
			}
			if act.StatedPosition != nil {
				acts[i]["position"] = *act.StatedPosition
			}
		}
		return acts
	}
	at := func(show textActShow) map[string]int {
		places := map[string]int{}
		for _, act := range show.TextActs {
			places[act.Name] = act.Position
		}
		return places
	}

	for title, tc := range map[string]struct {
		artists  []map[string]any
		acts     []map[string]any
		before   map[string]int
		joined   []map[string]any
		expected map[string]int
	}{
		"Nobody Placed": {
			artists:  []map[string]any{},
			acts:     []map[string]any{{"name": "DJ One", "kind": "DJ set"}, {"name": "DJ Two"}},
			before:   map[string]int{"DJ One": 0, "DJ Two": 1},
			joined:   []map[string]any{{"name": "Band A"}},
			expected: map[string]int{"DJ One": 1, "DJ Two": 2},
		},
		"Placed First": {
			artists:  []map[string]any{},
			acts:     []map[string]any{{"name": "Host", "position": 0}, {"name": "DJ One"}},
			before:   map[string]int{"Host": 0, "DJ One": 1},
			joined:   []map[string]any{{"name": "Band A"}},
			expected: map[string]int{"Host": 0, "DJ One": 2},
		},
		"Placed Past The End": {
			artists:  []map[string]any{{"name": "Band A"}},
			acts:     []map[string]any{{"name": "DJ One", "position": 2}},
			before:   map[string]int{"DJ One": 1},
			joined:   []map[string]any{{"name": "Band A"}, {"name": "Band B"}, {"name": "Band C"}},
			expected: map[string]int{"DJ One": 2},
		},
	} {
		body := partyBody(title)
		body["venues"] = []map[string]any{{"name": title + " Room", "city": "Phoenix", "state": "AZ"}}
		body["artists"], body["text_acts"] = tc.artists, tc.acts
		res := api.Post("/shows", body)
		created := decode(res.Code, res.Body.Bytes())
		s.Equal(tc.before, at(created), title)

		res = api.Put(fmt.Sprintf("/shows/%d", created.ID), map[string]any{"artists": tc.artists, "text_acts": unchanged(created)})
		saved := decode(res.Code, res.Body.Bytes())
		s.Equal(created.TextActs, saved.TextActs, title)

		res = api.Put(fmt.Sprintf("/shows/%d", created.ID), map[string]any{"artists": tc.joined, "text_acts": unchanged(saved)})
		s.Equal(tc.expected, at(decode(res.Code, res.Body.Bytes())), title)
	}
}

// The artists and the text-only names share one cap, whichever of the two a
// request sends.
func (s *ShowHandlerIntegrationSuite) TestTextActs_UpdateCountsTheWholeBill() {
	api := s.createErrorsAPI(testhelpers.CreateAdminUser(s.deps.DB))
	names := func(prefix string, n int) []map[string]any {
		out := make([]map[string]any, n)
		for i := range out {
			out[i] = map[string]any{"name": fmt.Sprintf("%s %d", prefix, i)}
		}
		return out
	}
	body := partyBody("Emo Night")
	body["artists"], body["text_acts"] = names("Band", 2), names("DJ", maxShowArtists-2)
	res := api.Post("/shows", body)
	s.Require().Equal(http.StatusOK, res.Code, res.Body.String())
	var show textActShow
	s.Require().NoError(json.Unmarshal(res.Body.Bytes(), &show))

	for name, change := range map[string]map[string]any{
		"artists alone":   {"artists": names("Band", 3)},
		"text acts alone": {"text_acts": names("DJ", maxShowArtists-1)},
	} {
		res := api.Put(fmt.Sprintf("/shows/%d", show.ID), change)
		s.Equal(http.StatusUnprocessableEntity, res.Code, name)
		s.Contains(res.Body.String(), `"location":"body.text_acts"`, name)
	}
	res = api.Put(fmt.Sprintf("/shows/%d", show.ID), map[string]any{"artists": names("Band", 3), "text_acts": names("DJ", 1)})
	s.Equal(http.StatusOK, res.Code, res.Body.String())
}

func (s *VenueHandlerIntegrationSuite) TestGetVenueShows_ExcludePartyNights() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Party Bar", "Phoenix", "AZ")
	for i, title := range []string{"Emo Night", "Film Music Live"} {
		show := testhelpers.CreateFutureApprovedShow(s.deps.DB, user.ID, title, 7+i)
		s.Require().NoError(s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID).Error)
		s.Require().NoError(s.deps.DB.Exec("UPDATE shows SET is_party_night = ? WHERE id = ?", i == 0, show.ID).Error)
		s.Require().NoError(s.deps.DB.Exec("DELETE FROM show_artists WHERE show_id = ?", show.ID).Error)
	}
	for exclude, want := range map[bool]int64{false: 2, true: 1} {
		resp, err := s.handler.GetVenueShowsHandler(s.deps.Ctx, &GetVenueShowsRequest{
			VenueID: fmt.Sprint(venue.ID), TimeFilter: "upcoming", ExcludePartyNights: exclude,
		})
		s.Require().NoError(err)
		s.Equal(want, resp.Body.Total)
		s.Len(resp.Body.Shows, int(want))
	}
}

func (s *ShowHandlerIntegrationSuite) assertArtistOrTitleRefusal(code int, raw []byte) {
	s.Equal(http.StatusUnprocessableEntity, code, string(raw))
	var problem struct {
		Detail string `json:"detail"`
		Errors []struct {
			Message  string         `json:"message"`
			Location string         `json:"location"`
			Value    map[string]any `json:"value"`
		} `json:"errors"`
	}
	s.Require().NoError(json.Unmarshal(raw, &problem))
	s.Equal("Add an artist or a show title.", problem.Detail)
	s.Require().Len(problem.Errors, 1)
	s.Equal("Add an artist or a show title.", problem.Errors[0].Message)
	s.Equal("SHOW_ARTIST_OR_TITLE_REQUIRED", problem.Errors[0].Value["code"])
}

func (s *ShowHandlerIntegrationSuite) TestTextActs_CreateRefusalsOverHTTP() {
	api := s.createErrorsAPI(testhelpers.CreateAdminUser(s.deps.DB))

	for name, change := range map[string]func(map[string]any){
		"no artist, no title":        func(b map[string]any) { delete(b, "title") },
		"empty artists, blank title": func(b map[string]any) { b["artists"], b["title"] = []any{}, "  " },
		"only a text-only name": func(b map[string]any) {
			delete(b, "title")
			b["text_acts"] = []map[string]any{{"name": "DJ Example"}}
		},
	} {
		body := partyBody("Emo Night")
		change(body)
		res := api.Post("/shows", body)
		s.Run(name, func() { s.assertArtistOrTitleRefusal(res.Code, res.Body.Bytes()) })
	}

	tooMany := make([]map[string]any, maxShowArtists+1)
	for i := range tooMany {
		tooMany[i] = map[string]any{"name": fmt.Sprintf("DJ %d", i)}
	}
	for location, acts := range map[string]any{
		"body.text_acts[1].name":     []map[string]any{{"name": "DJ Example"}, {"name": " dj example "}},
		"body.text_acts[0].name":     []map[string]any{{"name": "   "}},
		"body.text_acts":             tooMany,
		"body.text_acts[0].position": []map[string]any{{"name": "DJ Example", "position": -1}},
	} {
		body := partyBody("Emo Night")
		body["text_acts"] = acts
		res := api.Post("/shows", body)
		s.Equal(http.StatusUnprocessableEntity, res.Code, location)
		s.Contains(res.Body.String(), `"location":"`+location+`"`)
	}

	var shows int64
	s.Require().NoError(s.deps.DB.Table("shows").Count(&shows).Error)
	s.Zero(shows)

	s.Equal(http.StatusOK, api.Post("/shows", partyBody("Emo Night")).Code)
	res := api.Post("/shows", partyBody("EMO NIGHT"))
	s.Equal(http.StatusUnprocessableEntity, res.Code)
	s.Contains(res.Body.String(), "SHOW_DUPLICATE")
}
