package routes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// The routes that report or change a show follow the detail route's visibility
// rule: to a caller who may not see the show they answer as for a show that does
// not exist. Driven through the real router, so the answers compared are the
// whole ones a client gets.
func TestShowWriteRoutesFollowShowVisibility(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	sc := services.NewServiceContainer(td.DB, cfg)
	router := chi.NewRouter()
	SetupRoutes(router, sc, cfg)

	submitter := testhelpers.CreateTestUser(td.DB)
	stranger := testhelpers.CreateTestUser(td.DB)
	admin := testhelpers.CreateAdminUser(td.DB)
	tokens := map[uint]string{}
	for _, u := range []*authm.User{submitter, stranger, admin} {
		token, err := sc.JWT.CreateToken(u)
		if err != nil {
			t.Fatalf("mint token for user %d: %v", u.ID, err)
		}
		tokens[u.ID] = token
	}

	const missingID = uint(99999999)
	const requestID = "11111111-2222-4333-8444-555555555555"

	requests := 0
	do := func(t *testing.T, method, path, body string, user *authm.User) (int, string) {
		t.Helper()
		var req *http.Request
		if body == "" {
			req = httptest.NewRequest(method, path, nil)
		} else {
			req = httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		// The report routes are limited per address, and some answers carry the
		// request id.
		requests++
		req.RemoteAddr = fmt.Sprintf("10.1.%d.%d:100", requests/250, requests%250+1)
		req.Header.Set("X-Request-ID", requestID)
		req.AddCookie(&http.Cookie{Name: "auth_token", Value: tokens[user.ID]})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	newShow := func(t *testing.T, status catalogm.ShowStatus) uint {
		t.Helper()
		show := testhelpers.CreateApprovedShow(td.DB, submitter.ID, fmt.Sprintf("Write Route Show %d", requests))
		if err := td.DB.Model(show).Update("status", status).Error; err != nil {
			t.Fatalf("set status %s: %v", status, err)
		}
		assertShowStatus(t, td.DB, show.ID, status)
		return show.ID
	}
	setStatus := func(t *testing.T, showID uint, status catalogm.ShowStatus) {
		t.Helper()
		if err := td.DB.Model(&catalogm.Show{}).Where("id = ?", showID).Update("status", status).Error; err != nil {
			t.Fatalf("set status %s: %v", status, err)
		}
	}
	reportCount := func(t *testing.T, showID uint) int64 {
		t.Helper()
		var shows, entities int64
		if err := td.DB.Model(&communitym.ShowReport{}).Where("show_id = ?", showID).Count(&shows).Error; err != nil {
			t.Fatal(err)
		}
		if err := td.DB.Model(&communitym.EntityReport{}).
			Where("entity_type = ? AND entity_id = ?", "show", showID).Count(&entities).Error; err != nil {
			t.Fatal(err)
		}
		return shows + entities
	}

	hiddenStatuses := []catalogm.ShowStatus{
		catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected,
	}
	always := func(code int) func(catalogm.ShowStatus) int {
		return func(catalogm.ShowStatus) int { return code }
	}
	onlyFrom := func(from catalogm.ShowStatus) func(catalogm.ShowStatus) int {
		return func(status catalogm.ShowStatus) int {
			if status == from {
				return http.StatusOK
			}
			return http.StatusUnprocessableEntity
		}
	}

	const reportBody = `{"report_type":"cancelled","details":"cancelled by the venue"}`
	routes := []struct {
		name, method, path, body string
		missing                  int
		strangerOnPublic         int
		// allowed is what the submitter and an admin get for a hidden show.
		allowed func(catalogm.ShowStatus) int
	}{
		{"report", http.MethodPost, "/shows/%d/report", reportBody, 422, 200, always(200)},
		{"entity report", http.MethodPost, "/shows/%d/entity-report", reportBody, 404, 200, always(200)},
		{"edit", http.MethodPut, "/shows/%d", `{"title":"Renamed"}`, 404, 403, always(200)},
		{"delete", http.MethodDelete, "/shows/%d", "", 404, 403, always(204)},
		{"unpublish", http.MethodPost, "/shows/%d/unpublish", "", 404, 403, onlyFrom(catalogm.ShowStatusApproved)},
		{"make private", http.MethodPost, "/shows/%d/make-private", "", 404, 403, onlyFrom(catalogm.ShowStatusPending)},
		{"publish", http.MethodPost, "/shows/%d/publish", "", 404, 403, onlyFrom(catalogm.ShowStatusPrivate)},
		{"sold out", http.MethodPost, "/shows/%d/sold-out", `{"value":true}`, 404, 403, always(200)},
		{"cancelled", http.MethodPost, "/shows/%d/cancelled", `{"value":true}`, 404, 403, always(200)},
	}

	for _, r := range routes {
		t.Run(r.name, func(t *testing.T) {
			call := func(showID uint, user *authm.User) (int, string) {
				code, body := do(t, r.method, fmt.Sprintf(r.path, showID), r.body, user)
				// One answer names the id the caller sent.
				return code, strings.ReplaceAll(body, fmt.Sprintf("show %d", showID), "show <id>")
			}

			missingCode, missingBody := call(missingID, stranger)
			if missingCode != r.missing {
				t.Fatalf("a missing show = %d, want %d; body: %s", missingCode, r.missing, missingBody)
			}

			if code, body := call(newShow(t, catalogm.ShowStatusApproved), stranger); code != r.strangerOnPublic {
				t.Errorf("a public show, as a stranger = %d, want %d; body: %s", code, r.strangerOnPublic, body)
			}

			for _, status := range hiddenStatuses {
				hidden := newShow(t, status)
				if code, body := call(hidden, stranger); code != missingCode || body != missingBody {
					t.Errorf("a %s show, as a stranger = %d %s, a missing one = %d %s",
						status, code, body, missingCode, missingBody)
				}
				assertShowStatus(t, td.DB, hidden, status)
				if n := reportCount(t, hidden); n != 0 {
					t.Errorf("a refused call left %d report(s) on a %s show", n, status)
				}

				for who, user := range map[string]*authm.User{"its submitter": submitter, "an admin": admin} {
					if code, body := call(newShow(t, status), user); code != r.allowed(status) {
						t.Errorf("a %s show, as %s = %d, want %d; body: %s", status, who, code, r.allowed(status), body)
					}
				}
			}
		})
	}

	// A caller who reported a show while it was public gets neither "already
	// reported" nor the report itself once they may not see the show.
	t.Run("an earlier report", func(t *testing.T) {
		mine := func(showID uint, user *authm.User) (int, string) {
			return do(t, http.MethodGet, fmt.Sprintf("/shows/%d/my-report", showID), "", user)
		}
		_, missingMine := mine(missingID, stranger)

		for _, path := range []string{"/shows/%d/report", "/shows/%d/entity-report"} {
			report := func(showID uint, user *authm.User) (int, string) {
				code, body := do(t, http.MethodPost, fmt.Sprintf(path, showID), reportBody, user)
				return code, strings.ReplaceAll(body, fmt.Sprintf("show %d", showID), "show <id>")
			}
			missingCode, missingBody := report(missingID, stranger)

			showID := newShow(t, catalogm.ShowStatusApproved)
			for who, user := range map[string]*authm.User{"stranger": stranger, "submitter": submitter} {
				if code, body := report(showID, user); code != http.StatusOK {
					t.Fatalf("POST %s on a public show, as the %s = %d; body: %s", path, who, code, body)
				}
			}

			for _, status := range hiddenStatuses {
				setStatus(t, showID, status)
				if code, body := report(showID, stranger); code != missingCode || body != missingBody {
					t.Errorf("POST %s again on a %s show = %d %s, on a missing one = %d %s",
						path, status, code, body, missingCode, missingBody)
				}
				if code, body := mine(showID, stranger); code != http.StatusOK || body != missingMine {
					t.Errorf("my-report on a %s show = %d %s, on a missing one = %s", status, code, body, missingMine)
				}
			}
			if path != "/shows/%d/report" {
				continue
			}
			if _, body := mine(showID, submitter); body == missingMine {
				t.Errorf("my-report withheld the submitter's own report on their own show; body: %s", body)
			}
			setStatus(t, showID, catalogm.ShowStatusApproved)
			if _, body := mine(showID, stranger); body == missingMine {
				t.Errorf("my-report stayed empty after the show became public again; body: %s", body)
			}
		}
	})
}
