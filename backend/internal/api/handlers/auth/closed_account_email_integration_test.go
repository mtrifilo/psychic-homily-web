package auth

import (
	"context"
	"sync"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/testutil"
)

// sentAuthEmail is one email a sentEmails saw. token is kept for a recovery
// email only.
type sentAuthEmail struct {
	kind  authm.AuthEmailKind
	to    string
	token string
}

// sentEmails records what the outbox poller sends.
type sentEmails struct {
	mu   sync.Mutex
	sent []sentAuthEmail
}

func (e *sentEmails) add(kind authm.AuthEmailKind, to, token string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = append(e.sent, sentAuthEmail{kind: kind, to: to, token: token})
	return nil
}

// kinds returns the kinds sent so far, in order.
func (e *sentEmails) kinds() []authm.AuthEmailKind {
	e.mu.Lock()
	defer e.mu.Unlock()
	kinds := []authm.AuthEmailKind{}
	for _, email := range e.sent {
		kinds = append(kinds, email.kind)
	}
	return kinds
}

func (e *sentEmails) service() *testhelpers.MockEmailService {
	return &testhelpers.MockEmailService{
		IsConfiguredFn: func() bool { return true },
		SendMagicLinkEmailFn: func(to, _ string) error {
			return e.add(authm.AuthEmailKindMagicLink, to, "")
		},
		SendVerificationEmailFn: func(to, _ string) error {
			return e.add(authm.AuthEmailKindVerification, to, "")
		},
		SendPasswordResetEmailFn: func(to, _ string) error {
			return e.add(authm.AuthEmailKindPasswordReset, to, "")
		},
		SendAccountRecoveryEmailFn: func(to, token string, _ int) error {
			return e.add(authm.AuthEmailKindAccountRecovery, to, token)
		},
	}
}

// newAuthHandlerRecordingSends builds the handler around the real services and
// the real outbox, and records the emails the outbox sends.
func (s *AuthHandlerIntegrationSuite) newAuthHandlerRecordingSends() (*AuthHandler, *sentEmails) {
	emails := &sentEmails{}
	sender := emails.service()
	jwtSvc := auth.NewJWTService(s.deps.DB, s.cfg, s.deps.UserService)
	return NewAuthHandler(
		auth.NewAuthService(s.deps.DB, s.cfg, s.deps.UserService),
		jwtSvc,
		s.deps.UserService,
		sender,
		auth.NewAuthEmailOutbox(s.deps.DB, s.deps.UserService, jwtSvc, sender),
		notification.NewDiscordService(s.cfg),
		nil,
		s.cfg,
	), emails
}

// emailRequest is one of the requests that emails an account a link, by the
// address alone. send makes the request and returns the answer's body.
type emailRequest struct {
	name string
	kind authm.AuthEmailKind
	send func(h *AuthHandler, email string) any
}

func (s *AuthHandlerIntegrationSuite) emailRequests() []emailRequest {
	return []emailRequest{
		{"magic-link", authm.AuthEmailKindMagicLink, func(h *AuthHandler, email string) any {
			input := &SendMagicLinkRequest{}
			input.Body.Email = email
			input.Body.ReturnTo = "/library"
			resp, err := h.SendMagicLinkHandler(context.Background(), input)
			s.Require().NoError(err)
			return resp.Body
		}},
		{"password-reset", authm.AuthEmailKindPasswordReset, func(h *AuthHandler, email string) any {
			resp, err := h.RequestPasswordResetHandler(context.Background(), resetRequest(email))
			s.Require().NoError(err)
			return resp.Body
		}},
	}
}

func (s *AuthHandlerIntegrationSuite) removePassword(userID uint) {
	s.Require().NoError(s.deps.DB.Model(&authm.User{}).Where("id = ?", userID).
		Update("password_hash", nil).Error)
}

// A sign-in link request and a password reset request each send a deleted
// account that is still recoverable the recovery email if its address is
// verified, with or without a password. Any other closed account is sent
// nothing: one with an unverified address may be a squat on the address of
// whoever is asking. Every answer is the unknown address's.
func (s *AuthHandlerIntegrationSuite) TestEmailRequests_ByAccountState() {
	recovery := []authm.AuthEmailKind{authm.AuthEmailKindAccountRecovery}
	nothing := []authm.AuthEmailKind{}
	states := []struct {
		name  string
		apply func(userID uint)
		// want is the emails sent; nil is the kind the request asks for.
		want []authm.AuthEmailKind
	}{
		{"open", s.verifyEmail, nil},
		{"recoverable", func(id uint) { s.verifyEmail(id); s.softDeleteUser(id) }, recovery},
		{"recoverable-unverified", s.softDeleteUser, nothing},
		{"recoverable-no-password", func(id uint) { s.verifyEmail(id); s.removePassword(id); s.softDeleteUser(id) }, recovery},
		{"past-window", func(id uint) { s.verifyEmail(id); s.softDeleteUserExpired(id) }, nothing},
		{"past-window-unverified", s.softDeleteUserExpired, nothing},
		{"deactivated", func(id uint) { s.verifyEmail(id); s.deactivateUser(id) }, nothing},
	}
	for _, request := range s.emailRequests() {
		for _, state := range states {
			s.Run(request.name+"/"+state.name, func() {
				h, emails := s.newAuthHandlerRecordingSends()
				address := request.name + "-" + state.name + "@test.com"
				user := s.createUserWithPassword(address, "strong-password-123!")
				state.apply(user.ID)

				s.Equal(request.send(h, "nobody@test.com"), request.send(h, address),
					"the answer is the unknown address's")
				s.runOutbox(h)

				want := state.want
				if want == nil {
					want = []authm.AuthEmailKind{request.kind}
				}
				s.Equal(want, emails.kinds())
				for _, email := range emails.sent {
					s.Equal(address, email.to)
				}
			})
		}
	}
}

// The recovery, sign-in link and password reset requests queue one kind for a
// recoverable account, so all three made before the poller runs send one email.
func (s *AuthHandlerIntegrationSuite) TestEmailRequests_RecoverableAccountGetsOneEmailForAllThree() {
	h, emails := s.newAuthHandlerRecordingSends()
	user := s.createUserWithPassword("one-recovery@test.com", "strong-password-123!")
	s.verifyEmail(user.ID)
	s.softDeleteUser(user.ID)

	recovery := &RequestAccountRecoveryRequest{}
	recovery.Body.Email = "one-recovery@test.com"
	for range 2 {
		for _, request := range s.emailRequests() {
			request.send(h, "one-recovery@test.com")
		}
		_, err := h.RequestAccountRecoveryHandler(context.Background(), recovery)
		s.Require().NoError(err)
	}
	s.runOutbox(h)
	s.runOutbox(h)

	s.Equal([]authm.AuthEmailKind{authm.AuthEmailKindAccountRecovery}, emails.kinds())
	s.Len(s.outboxRows(user.ID), 1)
}

// The email a sign-in link request sends carries a link that reopens the
// account.
func (s *AuthHandlerIntegrationSuite) TestSendMagicLink_RecoverableAccountCanRecoverFromTheEmail() {
	h, emails := s.newAuthHandlerRecordingSends()
	user := s.createUserWithPassword("recover-by-link@test.com", "strong-password-123!")
	s.verifyEmail(user.ID)
	s.softDeleteUser(user.ID)

	s.emailRequests()[0].send(h, "recover-by-link@test.com")
	s.runOutbox(h)
	s.Require().Len(emails.sent, 1)

	input := &ConfirmAccountRecoveryRequest{}
	input.Body.Token = emails.sent[0].token
	resp, err := h.ConfirmAccountRecoveryHandler(context.Background(), input)
	s.Require().NoError(err)
	s.True(resp.Body.Success, resp.Body.Message)
	s.True(s.reloadUser(user.ID).CanSignIn())
}

// An account recovered between the request and the send gets no recovery email.
func (s *AuthHandlerIntegrationSuite) TestEmailRequests_RecoveredBeforeTheSendGetsNothing() {
	for _, request := range s.emailRequests() {
		s.Run(request.name, func() {
			h, emails := s.newAuthHandlerRecordingSends()
			address := request.name + "-reopened@test.com"
			user := s.createUserWithPassword(address, "strong-password-123!")
			s.verifyEmail(user.ID)
			s.softDeleteUser(user.ID)

			request.send(h, address)
			testutil.ReopenAccount(s.T(), s.deps.DB, user.ID)
			s.runOutbox(h)

			s.Empty(emails.kinds())
			rows := s.outboxRows(user.ID)
			s.Require().Len(rows, 1)
			s.Equal(authm.AuthEmailStatusSkipped, rows[0].Status)
		})
	}
}
