package user

import (
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/shared"
)

// SoftDeletePasswordlessAccount closes an account that has no password for a
// session that has not been revoked, and never one that holds a password by
// the time it writes.

func (suite *UserServiceIntegrationTestSuite) assertStillOpen(userID uint) {
	suite.T().Helper()
	stored := suite.reloadAccount(userID)
	suite.True(stored.IsActive)
	suite.Nil(stored.DeletedAt)
}

func (suite *UserServiceIntegrationTestSuite) assertPasswordRequired(err error) {
	suite.T().Helper()
	var refusal *apperrors.AuthError
	suite.Require().ErrorAs(err, &refusal, "got %v", err)
	suite.Equal(apperrors.CodeValidationFailed, refusal.Code)
	suite.Equal("Password is required", refusal.Message)
}

func (suite *UserServiceIntegrationTestSuite) TestSoftDeletePasswordlessAccount_ClosesAndRevokes() {
	for name, hash := range map[string]*string{"absent": nil, "empty": stringPtr("")} {
		suite.Run(name, func() {
			user := &authm.User{Email: stringPtr("delpwless-" + name + "@example.com"), PasswordHash: hash, IsActive: true}
			suite.Require().NoError(suite.db.Create(user).Error)

			suite.Require().NoError(suite.userService.SoftDeletePasswordlessAccount(user.ID, stringPtr("moving on"), nil))

			closed := suite.reloadAccount(user.ID)
			suite.False(closed.IsActive)
			suite.NotNil(closed.DeletedAt)
			suite.NotNil(closed.SessionsValidAfter, "closing the account revokes its sessions")
			suite.Require().NotNil(closed.DeletionReason)
			suite.Equal("moving on", *closed.DeletionReason)
		})
	}
}

// The delete waits on the row lock a password set holds, and then finds the
// password. The overlap is forced: the delete starts while the set holds the
// row, between its account check and its write.
func (suite *UserServiceIntegrationTestSuite) TestSoftDeletePasswordlessAccount_PasswordSetFirstRefuses() {
	owner := suite.createLiveAccount("delpwless-set-first@example.com")

	var deletion <-chan error
	setter, ran := suite.serviceWithWriteBeforeItsFirstUpdate(func(*gorm.DB) {
		deletion = suite.startOnAnotherConnection(func() error {
			return suite.userService.SoftDeletePasswordlessAccount(owner.ID, nil, nil)
		})
	})

	suite.Require().NoError(setter.SetPassword(owner.ID, "FirstPassword1!", nil))
	suite.Require().True(*ran, "the delete must start inside the set's transaction")
	suite.assertPasswordRequired(<-deletion)
	suite.assertStillOpen(owner.ID)
}

// The other order: a password set that overlaps a delete holding the row finds
// the account closed.
func (suite *UserServiceIntegrationTestSuite) TestSoftDeletePasswordlessAccount_DeleteFirstRefusesTheSet() {
	owner := suite.createLiveAccount("delpwless-delete-first@example.com")

	var set <-chan error
	deleter, ran := suite.serviceWithWriteBeforeItsFirstUpdate(func(*gorm.DB) {
		set = suite.startOnAnotherConnection(func() error {
			return suite.userService.SetPassword(owner.ID, "FirstPassword1!", nil)
		})
	})

	suite.Require().NoError(deleter.SoftDeletePasswordlessAccount(owner.ID, nil, nil))
	suite.Require().True(*ran, "the set must start inside the delete's transaction")
	suite.ErrorIs(<-set, shared.ErrSessionAccountClosed)
	suite.False(suite.accountHasPassword(owner.ID))
	suite.NotNil(suite.reloadAccount(owner.ID).DeletedAt)
}

func (suite *UserServiceIntegrationTestSuite) TestSoftDeletePasswordlessAccount_RevokedSessionRefused() {
	suite.Run("revoked inside the window", func() {
		owner := suite.createLiveAccount("delpwless-revoked@example.com")
		svc, ran := suite.serviceWithWriteBeforeItsFirstQuery(func() { suite.revokeSessions(owner.ID) })

		err := svc.SoftDeletePasswordlessAccount(owner.ID, nil, owner.SessionsValidAfter)
		suite.Require().True(*ran, "the revocation must land inside the delete's window")
		suite.assertSessionRevoked(err)
		suite.assertStillOpen(owner.ID)
	})

	suite.Run("minted after the revocation", func() {
		owner := suite.createLiveAccount("delpwless-after-revocation@example.com")
		revokedAt := suite.revokeSessions(owner.ID)

		suite.Require().NoError(suite.userService.SoftDeletePasswordlessAccount(owner.ID, nil, &revokedAt))
		suite.NotNil(suite.reloadAccount(owner.ID).DeletedAt)
	})
}

// A second delete keeps the first one's date and reason.
func (suite *UserServiceIntegrationTestSuite) TestSoftDeletePasswordlessAccount_ClosedAccountRefused() {
	owner := suite.createLiveAccount("delpwless-twice@example.com")
	suite.Require().NoError(suite.userService.SoftDeletePasswordlessAccount(owner.ID, stringPtr("first"), nil))
	first := suite.reloadAccount(owner.ID)

	err := suite.userService.SoftDeletePasswordlessAccount(owner.ID, stringPtr("second"), nil)
	suite.ErrorIs(err, shared.ErrSessionAccountClosed)

	stored := suite.reloadAccount(owner.ID)
	suite.True(stored.DeletedAt.Equal(*first.DeletedAt))
	suite.Equal("first", *stored.DeletionReason)
}

func (suite *UserServiceIntegrationTestSuite) TestSoftDeletePasswordlessAccount_NotFound() {
	err := suite.userService.SoftDeletePasswordlessAccount(999999, nil, nil)
	suite.Require().ErrorIs(err, gorm.ErrRecordNotFound)
}
