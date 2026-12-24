package routes

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/legal"
	"psychic-homily-backend/internal/testutil/signupconsent"
)

// Sign-ups driven through the ROUTER, over the container's own recorder: the
// returnTo binds from the query, the steps reach the table from the background
// writer, and a request the sign-in budget refuses is never counted.
func TestSignupSteps_CountedBehindTheAuthBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	f := newPasswordResetFixture(t)
	total := func(step, source string) int64 {
		var n int64
		if err := f.td.DB.Raw("SELECT COALESCE(SUM(count), 0) FROM signup_step_counts WHERE step = ? AND source = ?",
			step, source).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	register := func(i int) int {
		body := fmt.Sprintf(`{"email":"steps-%d@test.com","password":"very-strong-password-123!","terms_accepted":true,
			"terms_version":%q,"privacy_version":%q,"date_of_birth":%q}`,
			i, legal.CurrentTermsVersion, legal.CurrentPrivacyVersion, signupconsent.AdultDateOfBirth)
		return f.post(t, "/auth/register?returnTo=%2Fshows%2Fsome-band", body, "").Code
	}

	refused := 0
	for i := range middleware.AuthRequestsPerMinute + 5 {
		if register(i) == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("the auth budget refused nothing, so this proves nothing about it")
	}
	allowed := int64(middleware.AuthRequestsPerMinute + 5 - refused)

	deadline := time.Now().Add(10 * time.Second)
	for total("created", "show") < allowed && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if started, created := total("started", "show"), total("created", "show"); started != allowed || created != allowed {
		t.Fatalf("started %d, created %d, want %d of each", started, created, allowed)
	}

	// The follow route's service counts on the same recorder.
	var userID uint
	if err := f.td.DB.Raw("SELECT id FROM users WHERE email = 'steps-0@test.com'").Scan(&userID).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.sc.Follow.Follow(userID, "artist", 1); err != nil {
		t.Fatal(err)
	}
	for total("first_mark", "unknown") < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := total("first_mark", "unknown"); got != 1 {
		t.Fatalf("first_mark = %d, want 1", got)
	}
}
