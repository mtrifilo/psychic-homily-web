package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	autherrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/legal"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
)

// newUserNotices records every account a handler announces through
// DiscordServiceInterface.NotifyNewUser.
type newUserNotices struct {
	users []*authm.User
}

func (n *newUserNotices) discord() *testhelpers.MockDiscordService {
	return &testhelpers.MockDiscordService{
		NotifyNewUserFn: func(user *authm.User) { n.users = append(n.users, user) },
	}
}

func (n *newUserNotices) ids() []uint {
	ids := make([]uint, 0, len(n.users))
	for _, user := range n.users {
		ids = append(ids, user.ID)
	}
	return ids
}

// --- the "Create your account" step ---

// The sign-in callback holds a new identity without creating an account, and
// the step that creates it announces it once.
func (s *OAuthHandlerIntegrationSuite) TestSignupNotice_StepThatCreatesTheAccountSendsOne() {
	identity := s.stepIdentity("notice-created")
	token := s.startStep(identity)
	s.Zero(s.accountsFor(identity.Email), "the callback creates no account")
	notices := &newUserNotices{}

	resp := s.stepAPINotifying(notices.discord()).Post(OAuthFinishSignupRoute, pendingCookieHeader(token), validStepBody("1990-01-01"))

	s.Equal(true, s.decode(resp)["success"], resp.Body.String())
	var user authm.User
	s.Require().NoError(s.deps.DB.Where("email = ?", identity.Email).First(&user).Error)
	s.Equal([]uint{user.ID}, notices.ids())
}

// A second pending sign-up held for an identity the first one already turned
// into an account finishes into that account without announcing it again.
func (s *OAuthHandlerIntegrationSuite) TestSignupNotice_SecondStepForAnAccountsIdentitySendsNone() {
	identity := s.stepIdentity("notice-second-tab")
	firstTab := s.startStep(identity)
	secondTab := s.startStep(identity)
	notices := &newUserNotices{}
	api := s.stepAPINotifying(notices.discord())

	s.Equal(true, s.decode(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(firstTab), validStepBody("1990-01-01")))["success"])
	s.Require().Len(notices.users, 1)
	accountID := notices.users[0].ID

	second := s.decode(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(secondTab), validStepBody("1990-01-01")))
	s.Equal(true, second["success"])
	secondUser, ok := second["user"].(map[string]any)
	s.Require().True(ok, "the second finish signs in an account")
	s.Equal(float64(accountID), secondUser["id"])

	s.Equal([]uint{accountID}, notices.ids())
	s.Equal(int64(1), s.accountsFor(identity.Email))
}

// A returning identity's sign-in callback signs its account in and creates
// none. The callback cannot announce one: no NotifyNewUser site is in it,
// which TestNewUserNoticeIsSentOnlyWhereAccountsAreCreated (services/auth)
// pins.
func (s *OAuthHandlerIntegrationSuite) TestSignupNotice_ReturningCallbackCreatesNoAccount() {
	identity := s.stepIdentity("notice-returning")
	s.Equal(true, s.decode(s.stepAPI().Post(OAuthFinishSignupRoute, pendingCookieHeader(s.startStep(identity)), validStepBody("1990-01-01")))["success"])

	w, req := oauthCallbackRequest("google")
	s.newHandler(&mockOAuthCompleter{user: identity}).OAuthCallbackHTTPHandler(w, req)

	s.assertSignedIn(w)
	s.Nil(findCookie(w.Result(), oauthPendingSignupCookie.name), "a returning identity is not sent to the step")
	s.Equal(int64(1), s.accountsFor(identity.Email))
}

// An identity attached to an account that already existed, between the
// callback and the finish, signs that account in and announces nothing.
func (s *OAuthHandlerIntegrationSuite) TestSignupNotice_IdentityAttachedToAnExistingAccountSendsNone() {
	identity := s.stepIdentity("notice-attached")
	token := s.startStep(identity)
	existing := &authm.User{Email: strPtr("notice-holder@test.com"), IsActive: true, EmailVerified: true}
	s.Require().NoError(s.deps.DB.Create(existing).Error)
	s.Require().NoError(s.deps.DB.Create(&authm.OAuthAccount{
		UserID: existing.ID, Provider: "google", ProviderUserID: identity.UserID,
	}).Error)
	notices := &newUserNotices{}

	body := s.decode(s.stepAPINotifying(notices.discord()).Post(OAuthFinishSignupRoute, pendingCookieHeader(token), validStepBody("1990-01-01")))

	s.Equal(true, body["success"])
	user, ok := body["user"].(map[string]any)
	s.Require().True(ok)
	s.Equal(float64(existing.ID), user["id"])
	s.Empty(notices.users)
	s.Zero(s.accountsFor(identity.Email))
}

// A refused step creates no account and announces nothing.
func (s *OAuthHandlerIntegrationSuite) TestSignupNotice_RefusedStepSendsNone() {
	notices := &newUserNotices{}
	api := s.stepAPINotifying(notices.discord())

	unticked := s.stepIdentity("notice-unticked")
	body := validStepBody("1990-01-01")
	body["terms_accepted"] = false
	s.requireRefusal(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(s.startStep(unticked)), body), autherrors.CodeTermsAcceptanceRequired)

	underAge := s.stepIdentity("notice-under-age")
	s.requireRefusal(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(s.startStep(underAge)),
		validStepBody(dateOfBirthAged(legal.MinSignupAge-1))), autherrors.CodeAgeConfirmationRequired)

	taken := s.stepIdentity("notice-taken")
	takenToken := s.startStep(taken)
	s.Require().NoError(s.deps.DB.Create(&authm.User{Email: strPtr(taken.Email), IsActive: true, EmailVerified: true}).Error)
	s.requireRefusal(api.Post(OAuthFinishSignupRoute, pendingCookieHeader(takenToken), validStepBody("1990-01-01")), autherrors.CodeOAuthLinkRefused)

	s.requireRefusal(api.Post(OAuthFinishSignupRoute, pendingCookieHeader("not-a-token"), validStepBody("1990-01-01")), autherrors.CodeOAuthSignupExpired)

	s.Empty(notices.users)
	s.Zero(s.accountsFor(unticked.Email))
	s.Zero(s.accountsFor(underAge.Email))
}

// The notice follows the completion's created result alone: the response is
// the same whether or not one is sent, and a completion that fails or is
// refused sends none.
func TestFinishSignupHandler_NoticeFollowsTheCreatedResult(t *testing.T) {
	signup := &contracts.OAuthPendingSignup{
		Identity: contracts.OAuthIdentity{Provider: "google", Subject: "google-notice-unit", Email: "notice-unit@test.com"},
		ReturnTo: "/shows",
	}
	user := &authm.User{ID: 4242}

	finish := func(t *testing.T, completion *contracts.OAuthSignupCompletion, completeErr error) (*FinishOAuthSignupResponse, []*authm.User, error) {
		t.Helper()
		notices := &newUserNotices{}
		svc := &testhelpers.MockAuthService{
			PeekOAuthSignupFn:    func(string) (*contracts.OAuthPendingSignup, error) { return signup, nil },
			ConsumeOAuthSignupFn: func(string) (*contracts.OAuthPendingSignup, error) { return signup, nil },
			CompleteOAuthSignupFn: func(*contracts.OAuthPendingSignup, *contracts.OAuthSignupConsent, *string) (*contracts.OAuthSignupCompletion, error) {
				return completion, completeErr
			},
		}
		input := &FinishOAuthSignupRequest{Pending: "pending-token"}
		input.Body.TermsAccepted = true
		input.Body.TermsVersion = legal.CurrentTermsVersion
		input.Body.PrivacyVersion = legal.CurrentPrivacyVersion
		input.Body.DateOfBirth = "1990-01-01"
		resp, err := NewOAuthSignupHandler(svc, notices.discord(), testConfig()).FinishSignupHandler(context.Background(), input)
		return resp, notices.users, err
	}
	cookieNames := func(resp *FinishOAuthSignupResponse) []string {
		var names []string
		for _, c := range parsedSetCookies(t, resp.SetCookie) {
			names = append(names, c.Name)
		}
		return names
	}

	created, notices, err := finish(t, &contracts.OAuthSignupCompletion{User: user, Token: "session", AccountCreated: true}, nil)
	require.NoError(t, err)
	require.Len(t, notices, 1)
	assert.Same(t, user, notices[0])

	found, notices, err := finish(t, &contracts.OAuthSignupCompletion{User: user, Token: "session", AccountCreated: false}, nil)
	require.NoError(t, err)
	assert.Empty(t, notices)
	assert.Equal(t, created.Body, found.Body, "the notice does not change the response")
	assert.Equal(t, cookieNames(created), cookieNames(found))
	assert.True(t, created.Body.Success)

	refused, notices, err := finish(t, nil, autherrors.ErrOAuthLinkRefused("notice-unit@test.com"))
	require.NoError(t, err)
	assert.Empty(t, notices)
	assert.False(t, refused.Body.Success)
	assert.Equal(t, autherrors.CodeOAuthLinkRefused, refused.Body.ErrorCode)

	failed, notices, err := finish(t, nil, errors.New("database unavailable"))
	require.Error(t, err)
	assert.Empty(t, notices)
	assert.False(t, failed.Body.Success)
	assert.Equal(t, autherrors.CodeServiceUnavailable, failed.Body.ErrorCode)
}

// --- passkey sign-up ---

// A passkey sign-up creates its account at finish and announces it once; a
// refused finish creates none and announces nothing.
func (s *AuthHandlerIntegrationSuite) TestSignupNotice_PasskeySignupSendsOneAndARefusalNone() {
	notices := &newUserNotices{}
	api := newPasskeyWireAPI(s.T(), s.newPasskeyHandlerNotifying(newTestWebAuthnService(s.T(), s.deps.DB), notices.discord()))

	refusedEmail := "notice-passkey-refused@example.com"
	refusedChallenge, _, _ := s.beginPasskeySignup(api, refusedEmail)
	refused := api.Post("/auth/passkey/signup/finish", signupFinishBody(refusedChallenge, malformedCredential))
	s.Equal(http.StatusOK, refused.Code, refused.Body.String())
	s.Equal(false, decodeWireBody(s.T(), refused.Body.Bytes())["success"])
	s.Empty(notices.users)

	email := "notice-passkey@example.com"
	s.signUpWithPasskey(api, email)

	var user authm.User
	s.Require().NoError(s.deps.DB.Where("email = ?", email).First(&user).Error)
	s.Equal([]uint{user.ID}, notices.ids())
	s.requireNoAccount(refusedEmail)
}
