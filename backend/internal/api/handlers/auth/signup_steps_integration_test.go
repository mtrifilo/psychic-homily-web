package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/golang-jwt/jwt/v5"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/legal"
	authm "psychic-homily-backend/internal/models/auth"
	authsvc "psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/signupsteps"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/signupconsent"
)

// These run every way of signing up over the real services and the suite's
// database, and read the totals it leaves.

// signupStepTotals is every total, as "step source" to count, whatever day.
func signupStepTotals(deps *testhelpers.IntegrationDeps) map[string]int64 {
	var rows []struct {
		Step, Source string
		Total        int64
	}
	deps.DB.Raw("SELECT step, source, SUM(count) AS total FROM signup_step_counts GROUP BY step, source").Scan(&rows)
	out := map[string]int64{}
	for _, r := range rows {
		out[r.Step+" "+r.Source] = r.Total
	}
	return out
}

func passwordSignup(email, returnTo string) *RegisterRequest {
	input := &RegisterRequest{ReturnTo: returnTo}
	input.Body.Email = email
	input.Body.Password = "very-strong-password-123!"
	input.Body.TermsAccepted = true
	input.Body.TermsVersion = legal.CurrentTermsVersion
	input.Body.PrivacyVersion = legal.CurrentPrivacyVersion
	input.Body.DateOfBirth = signupconsent.AdultDateOfBirth
	return input
}

// countingAuthHandler is the auth handler with its steps counted, and the
// verification token the last sign-up emailed.
func (s *AuthHandlerIntegrationSuite) countingAuthHandler(breached ...string) (*AuthHandler, *string) {
	h, token := s.newAuthHandlerCapturingEmail(pwnedPasswordsListing(s.T(), breached...))
	h.SetSignupSteps(signupsteps.NewSynchronousRecorder(s.deps.DB))
	return h, token
}

func (s *AuthHandlerIntegrationSuite) TestSignupSteps_Password() {
	h, _ := s.countingAuthHandler()

	resp, err := h.RegisterHandler(context.Background(), passwordSignup("steps@test.com", "/shows/some-band?ref=x"))
	s.Require().NoError(err)
	s.Require().True(resp.Body.Success, resp.Body.Message)
	s.Equal(map[string]int64{"started show": 1, "created show": 1}, signupStepTotals(s.deps))

	// Submitting again is another start and no other account.
	resp, err = h.RegisterHandler(context.Background(), passwordSignup("steps@test.com", ""))
	s.Require().NoError(err)
	s.False(resp.Body.Success)
	s.Equal(map[string]int64{"started show": 1, "started unknown": 1, "created show": 1}, signupStepTotals(s.deps))
}

func (s *AuthHandlerIntegrationSuite) TestSignupSteps_PasswordDoubleSubmitCreatesOnce() {
	h, _ := s.countingAuthHandler()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = h.RegisterHandler(context.Background(), passwordSignup("double@test.com", "/"))
		}()
	}
	wg.Wait()
	s.Equal(map[string]int64{"started home": 4, "created home": 1}, signupStepTotals(s.deps))
}

// A request the form cannot send, and the refusal the form answers by sending
// the same submit again, are not starts; a refused password is.
func (s *AuthHandlerIntegrationSuite) TestSignupSteps_PasswordRefusals() {
	h, _ := s.countingAuthHandler("very-strong-password-123!")
	refused := func(change func(*RegisterRequest)) {
		input := passwordSignup("refused@test.com", "/artists/x")
		change(input)
		resp, err := h.RegisterHandler(context.Background(), input)
		s.Require().NoError(err)
		s.Require().False(resp.Body.Success)
	}
	refused(func(r *RegisterRequest) { r.Body.Email = "not an address" })
	refused(func(r *RegisterRequest) { r.Body.TermsAccepted = false })
	refused(func(r *RegisterRequest) { r.Body.TermsVersion = "1999-01-01" })
	s.Empty(signupStepTotals(s.deps))

	refused(func(*RegisterRequest) {})
	s.Equal(map[string]int64{"started artist": 1}, signupStepTotals(s.deps))
}

func (s *AuthHandlerIntegrationSuite) TestSignupSteps_VerifiedOnceUnderConcurrentConfirmations() {
	h, token := s.countingAuthHandler()
	_, err := h.RegisterHandler(context.Background(), passwordSignup("verify@test.com", ""))
	s.Require().NoError(err)
	s.Require().NotEmpty(*token)

	confirm := &ConfirmVerificationRequest{}
	confirm.Body.Token = *token
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := h.ConfirmVerificationHandler(context.Background(), confirm)
			s.NoError(err)
			s.True(resp.Body.Success, resp.Body.Message)
		}()
	}
	wg.Wait()
	_, err = h.ConfirmVerificationHandler(context.Background(), confirm)
	s.Require().NoError(err)

	s.Equal(int64(1), signupStepTotals(s.deps)["verified unknown"])
}

// No count can be written, and signing up and verifying answer as ever.
func (s *AuthHandlerIntegrationSuite) TestSignupSteps_FailedCountChangesNothing() {
	testutil.FailInserts(s.T(), s.deps.DB, "signup_step_counts")
	h, token := s.countingAuthHandler()

	resp, err := h.RegisterHandler(context.Background(), passwordSignup("uncounted@test.com", "/shows/x"))
	s.Require().NoError(err)
	s.True(resp.Body.Success, resp.Body.Message)
	s.NotEmpty(resp.SetCookie.Value)

	confirm := &ConfirmVerificationRequest{}
	confirm.Body.Token = *token
	confirmed, err := h.ConfirmVerificationHandler(context.Background(), confirm)
	s.Require().NoError(err)
	s.True(confirmed.Body.Success, confirmed.Body.Message)
	s.True(s.reloadUser(resp.Body.User.ID).EmailVerified)
	s.Empty(signupStepTotals(s.deps))
}

func (s *AuthHandlerIntegrationSuite) TestSignupSteps_Passkey() {
	h := s.newRealPasskeyHandler()
	h.SetSignupSteps(signupsteps.NewSynchronousRecorder(s.deps.DB))
	api := newPasskeyWireAPI(s.T(), h)

	challengeID, registration, _ := s.beginPasskeySignup(api, "passkey-steps@example.com")
	s.Equal(map[string]int64{"started unknown": 1}, signupStepTotals(s.deps))

	finish := map[string]any{"challenge_id": challengeID, "response": json.RawMessage(registration), "terms_accepted": true}
	requireWireSuccess(s.T(), api.Post("/auth/passkey/signup/finish?returnTo=%2Fvenues%2Fthe-room", finish))
	s.Equal(map[string]int64{"started unknown": 1, "created venue": 1}, signupStepTotals(s.deps))

	// The same finish again is refused and counts nothing.
	api.Post("/auth/passkey/signup/finish?returnTo=%2Fvenues%2Fthe-room", finish)
	s.Equal(int64(1), signupStepTotals(s.deps)["created venue"])

	api.Post("/auth/passkey/signup/begin?returnTo=%2Fvenues%2Fthe-room", signupBeginBody("another-steps@example.com"))
	s.Equal(int64(1), signupStepTotals(s.deps)["started venue"])
}

// A Google sign-up starts where the callback finds that no account holds the
// identity, keeps its page to the finish, and is verified as it is created
// because Google vouched for the address.
func (s *OAuthHandlerIntegrationSuite) TestSignupSteps_Google() {
	identity := s.stepIdentity("steps")
	token := s.startStep(identity, &http.Cookie{Name: oauthReturnToCookieName, Value: encodedReturnTo("/releases/an-album")})
	s.Equal(map[string]int64{"started release": 1}, signupStepTotals(s.deps))

	api := s.stepAPI()
	body := s.decode(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(token), validStepBody(dateOfBirthAged(30))))
	s.Require().Equal(true, body["success"], body)
	want := map[string]int64{"started release": 1, "created release": 1, "verified release": 1}
	s.Equal(want, signupStepTotals(s.deps))

	// A second submit of the step, and the account signing in later, count
	// nothing.
	s.decode(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(token), validStepBody(dateOfBirthAged(30))))
	w, req := oauthCallbackRequest("google")
	s.newHandler(&mockOAuthCompleter{user: identity}).OAuthCallbackHTTPHandler(w, req)
	s.Require().NotNil(findCookie(w.Result(), "auth_token"))
	s.Equal(want, signupStepTotals(s.deps))
}

// The home page is told apart from no page at all, and the step still sends
// both to the site root.
func (s *OAuthHandlerIntegrationSuite) TestSignupSteps_GoogleFromHomeAndFromNowhere() {
	api := s.stepAPI()
	for source, cookies := range map[string][]*http.Cookie{
		"home":    {{Name: oauthReturnToCookieName, Value: encodedReturnTo("/")}},
		"unknown": nil,
	} {
		token := s.startStep(s.stepIdentity(source), cookies...)
		body := s.decode(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(token), validStepBody(dateOfBirthAged(30))))
		s.Require().Equal(true, body["success"], body)
		s.Equal("/", body["return_to"])
		s.Equal(int64(1), signupStepTotals(s.deps)["started "+source])
		s.Equal(int64(1), signupStepTotals(s.deps)["created "+source])
	}
}

// Google cannot start a sign-up for an identity whose address an account
// holds. Proving the mailbox verifies that account's address, once, when it
// was not verified before.
func (s *OAuthHandlerIntegrationSuite) TestSignupSteps_MailboxProofVerifiesOnce() {
	for address, verified := range map[string]bool{"steps-new@test.com": false, "steps-held@test.com": true} {
		s.passwordAccount(address, verified)
		env := s.linkEnv()
		link := s.requestLink(env, s.startLink(collisionIdentity(address, "google-"+address)))
		s.Require().Equal(true, s.decode(s.verifyLink(env, link))["success"])
		s.verifyLink(env, link)
	}
	s.Equal(map[string]int64{"verified unknown": 1}, signupStepTotals(s.deps))
}

func (s *OAuthHandlerIntegrationSuite) TestSignupSteps_Apple() {
	h := NewAppleAuthHandler(presetClaimsAppleService{
		AppleAuthService: authsvc.NewAppleAuthService(s.deps.DB, s.cfg, s.jwtService()),
		claims: &contracts.AppleIdentityTokenClaims{
			Email:            "apple-steps@test.com",
			EmailVerified:    true,
			RegisteredClaims: jwt.RegisteredClaims{Subject: "apple-steps"},
		},
	}, &testhelpers.MockDiscordService{}, s.cfg)
	h.SetSignupSteps(signupsteps.NewSynchronousRecorder(s.deps.DB))
	callback := func() *AppleCallbackRequest {
		input := &AppleCallbackRequest{}
		input.Body.IdentityToken = "preset"
		return input
	}

	// Asked for consent: a sign-up that has started and created nothing.
	resp, err := h.AppleCallbackHandler(context.Background(), callback())
	s.Require().NoError(err)
	s.Require().False(resp.Body.Success)
	s.Equal(map[string]int64{"started unknown": 1}, signupStepTotals(s.deps))
	s.Require().NoError(s.deps.DB.Exec("DELETE FROM signup_step_counts").Error)

	input := callback()
	input.Body.TermsAccepted = true
	input.Body.TermsVersion = legal.CurrentTermsVersion
	input.Body.PrivacyVersion = legal.CurrentPrivacyVersion
	input.Body.AgeConfirmed = true
	input.Body.MinAgeAttested = legal.MinSignupAge
	// The retry lands on the account the first one created moments ago.
	for range 2 {
		resp, err = h.AppleCallbackHandler(context.Background(), input)
		s.Require().NoError(err)
		s.Require().True(resp.Body.Success, resp.Body.Message)
	}
	s.Equal(map[string]int64{"started unknown": 1, "created unknown": 1, "verified unknown": 1}, signupStepTotals(s.deps))
}

// The pending sign-up row, the one place a page is held between two requests,
// goes with the step, and no account carries it.
func (s *OAuthHandlerIntegrationSuite) TestSignupSteps_KeepsNoPageAfterTheStep() {
	identity := s.stepIdentity("no-page")
	token := s.startStep(identity, &http.Cookie{Name: oauthReturnToCookieName, Value: encodedReturnTo("/shows/secret-show")})
	s.decode(s.stepAPI().Post(OAuthFinishSignupRoute, pendingCookieHeader(token), validStepBody(dateOfBirthAged(30))))
	s.Zero(s.pendingRows(identity.UserID))

	var user authm.User
	s.Require().NoError(s.deps.DB.Where("email = ?", identity.Email).First(&user).Error)
	var row string
	s.Require().NoError(s.deps.DB.Raw("SELECT row_to_json(u)::text FROM users u WHERE id = ?", user.ID).Scan(&row).Error)
	s.NotContains(row, "secret-show")
}
