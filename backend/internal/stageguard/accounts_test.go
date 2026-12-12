package stageguard

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/testutil"
)

// Every valid test account here shares this mailbox.
const (
	testMailbox = "someone"
	testDomain  = "example.com"
)

func strPtr(s string) *string { return &s }

func validAccount(role string) *authm.User {
	acct := testAccounts[role]
	return &authm.User{
		ID:            4,
		Email:         strPtr(testMailbox + acct.Tag + "@" + testDomain),
		IsActive:      true,
		IsAdmin:       acct.Admin,
		EmailVerified: true,
	}
}

func validAnchor() *authm.User {
	anchor := validAccount(anchorRole)
	anchor.ID = 5
	return anchor
}

func TestCheckAccount_AllowsBothTestAccounts(t *testing.T) {
	assert.NoError(t, checkAccount(RoleUser, validAccount(RoleUser), validAnchor()))
	anchor := validAnchor()
	assert.NoError(t, checkAccount(anchorRole, anchor, anchor))

	upper := validAccount(RoleUser)
	upper.Email = strPtr("Someone+PSY-Stage-User@Example.com")
	assert.NoError(t, checkAccount(RoleUser, upper, validAnchor()), "the address is matched without case")
}

func TestCheckAccount_RefusesRoleNotAllowed(t *testing.T) {
	for _, role := range []string{"", "owner", "Admin", "USER", "superadmin", "user "} {
		err := checkAccount(role, validAccount(RoleUser), validAnchor())
		require.Error(t, err, "role %q", role)
		assert.Contains(t, err.Error(), "not allowed")
	}
}

func TestCheckAccount_RefusesAccountWithoutPlusTag(t *testing.T) {
	for _, email := range []string{
		"someone@example.com",
		"someone+psy-stage-admin@example.com", // the other role's tag
		"someone+psy-stage-user-x@example.com",
		"someone+psy-stage-userx@example.com",
		"psy-stage-user@example.com",
		"someone@psy-stage-user.example.com",
		"someone@example.com+psy-stage-user@",
		`"a+psy-stage-user@b"@example.com`,
		"someone+psy-stage-user",
	} {
		u := validAccount(RoleUser)
		u.Email = strPtr(email)
		assert.Error(t, checkAccount(RoleUser, u, validAnchor()), email)
	}
	noEmail := validAccount(RoleUser)
	noEmail.Email = nil
	assert.Error(t, checkAccount(RoleUser, noEmail, validAnchor()))
	assert.Error(t, checkAccount(RoleUser, nil, validAnchor()))
}

// Stage accepts public sign-ups, so a tagged address at another mailbox is a
// stranger's account; only the admin account's own mailbox is accepted.
func TestCheckAccount_RefusesTaggedAccountAtAnotherMailbox(t *testing.T) {
	for _, email := range []string{
		"stranger+psy-stage-user@example.com",
		"someone+psy-stage-user@stranger.example",
		"someone+psy-stage-user@example.com.stranger.example",
		"xsomeone+psy-stage-user@example.com",
	} {
		u := validAccount(RoleUser)
		u.Email = strPtr(email)
		err := checkAccount(RoleUser, u, validAnchor())
		require.Error(t, err, email)
		assert.Contains(t, err.Error(), "mailbox")
	}
}

func TestCheckAccount_RefusesWithoutAnAdminAnchor(t *testing.T) {
	assert.Error(t, checkAccount(RoleUser, validAccount(RoleUser), nil))

	unflagged := validAnchor()
	unflagged.IsAdmin = false
	assert.Error(t, checkAccount(RoleUser, validAccount(RoleUser), unflagged), "a tagged sign-up without the admin flag is no anchor")

	untagged := validAnchor()
	untagged.Email = strPtr("someone@example.com")
	assert.Error(t, checkAccount(RoleUser, validAccount(RoleUser), untagged))

	asAdmin := validAccount(RoleUser)
	asAdmin.IsAdmin = true
	assert.Error(t, checkAccount(anchorRole, asAdmin, validAnchor()), "the admin role accepts only the anchor's own address")
}

func TestCheckAccount_RefusesAdminFlagMismatch(t *testing.T) {
	promoted := validAccount(RoleUser)
	promoted.IsAdmin = true
	assert.Error(t, checkAccount(RoleUser, promoted, validAnchor()), "the user role never acts as an admin")
}

func TestCheckAccount_RefusesUnverifiedInactiveOrDeleted(t *testing.T) {
	unverified := validAccount(RoleUser)
	unverified.EmailVerified = false
	assert.Error(t, checkAccount(RoleUser, unverified, validAnchor()))

	inactive := validAccount(RoleUser)
	inactive.IsActive = false
	assert.Error(t, checkAccount(RoleUser, inactive, validAnchor()))

	deletedAt := time.Now()
	deleted := validAccount(RoleUser)
	deleted.DeletedAt = &deletedAt
	assert.Error(t, checkAccount(RoleUser, deleted, validAnchor()))

	deletedAnchor := validAnchor()
	deletedAnchor.IsActive = false
	deletedAnchor.DeletedAt = &deletedAt
	assert.Error(t, checkAccount(anchorRole, deletedAnchor, deletedAnchor))
}

// findAccounts against a real users table: tagged public sign-ups at other
// mailboxes, and tagged accounts without the admin flag, are never chosen and
// never block the lookup; two admin-flagged anchors do block it. The user
// lookup cannot match twice: users_lower_email_uniq makes the address unique
// without case.
func TestFindAccounts_PinsToTheAdminMailbox(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	testDB := testutil.SetupTestPostgres(t)
	defer testDB.Cleanup()
	conn := testDB.DB

	create := func(email string, admin bool) *authm.User {
		u := &authm.User{Email: strPtr(email), IsActive: true, EmailVerified: true}
		require.NoError(t, conn.Create(u).Error)
		if admin {
			require.NoError(t, conn.Model(u).Update("is_admin", true).Error)
			u.IsAdmin = true
		}
		return u
	}

	_, _, err := findAccounts(conn, RoleUser)
	require.Error(t, err, "no admin anchor yet")

	create("stranger+psy-stage-admin@stranger.example", false)
	create("stranger+psy-stage-user@stranger.example", false)
	_, _, err = findAccounts(conn, RoleUser)
	require.Error(t, err, "a tagged sign-up without the admin flag is no anchor")

	anchor := create("someone+psy-stage-admin@example.com", true)
	_, _, err = findAccounts(conn, RoleUser)
	require.Error(t, err, "the anchor's mailbox has no user account yet")

	user := create("someone+psy-stage-user@example.com", false)
	got, gotAnchor, err := findAccounts(conn, RoleUser)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
	assert.Equal(t, anchor.ID, gotAnchor.ID)
	require.NoError(t, checkAccount(RoleUser, got, gotAnchor))
	resolved, err := ResolveAccount(conn, RoleUser)
	require.NoError(t, err)
	assert.Equal(t, user.ID, resolved.ID)

	got, gotAnchor, err = findAccounts(conn, anchorRole)
	require.NoError(t, err)
	assert.Equal(t, anchor.ID, got.ID)
	assert.Equal(t, anchor.ID, gotAnchor.ID)

	_, _, err = findAccounts(conn, "owner")
	require.Error(t, err, "a role off the allowlist is refused before any lookup")

	deletedAt := time.Now()
	require.NoError(t, conn.Model(anchor).Updates(map[string]any{"is_active": false, "deleted_at": deletedAt}).Error)
	got, gotAnchor, err = findAccounts(conn, anchorRole)
	require.NoError(t, err, "a soft-deleted anchor is still found")
	assert.Error(t, checkAccount(anchorRole, got, gotAnchor), "and then refused")
	_, err = ResolveAccount(conn, anchorRole)
	assert.Error(t, err)

	create("other+psy-stage-admin@example.org", true)
	_, _, err = findAccounts(conn, RoleUser)
	require.Error(t, err, "two admin-flagged anchors are ambiguous")
	assert.Contains(t, err.Error(), "more than one")
}
