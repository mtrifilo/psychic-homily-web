package stageguard

import (
	"strings"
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
		EmailVerified: acct.Verified,
	}
}

func validAnchor() *authm.User {
	anchor := validAccount(anchorRole)
	anchor.ID = 5
	return anchor
}

// nonAnchorRoles are every role pinned to the anchor's mailbox.
func nonAnchorRoles() []string {
	var roles []string
	for _, role := range Roles() {
		if role != anchorRole {
			roles = append(roles, role)
		}
	}
	return roles
}

func TestRoleTable(t *testing.T) {
	assert.Equal(t, []string{RoleAdmin, RoleUnverified, RoleUser, RoleUser2}, Roles())
	for role, acct := range testAccounts {
		assert.Equal(t, role == anchorRole, acct.Admin, "only the anchor is an admin: %s", role)
		assert.Equal(t, role != RoleUnverified, acct.Verified, "only the unverified role requires an unverified address: %s", role)
		assert.Equal(t, role == RoleUser2 || role == RoleUnverified, acct.Creatable, "only user2 and unverified are made by a command: %s", role)
		for other, otherAcct := range testAccounts {
			if other != role {
				assert.False(t, strings.HasSuffix(acct.Tag, otherAcct.Tag), "%s's tag ends with %s's, so one address could carry both", role, other)
			}
		}
	}
	_, err := AccountFor("owner")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "admin, unverified, user, user2")
}

func TestCheckAccount_AllowsEveryTestAccount(t *testing.T) {
	for _, role := range nonAnchorRoles() {
		assert.NoError(t, checkAccount(role, validAccount(role), validAnchor()), role)
	}
	anchor := validAnchor()
	assert.NoError(t, checkAccount(anchorRole, anchor, anchor))

	upper := validAccount(RoleUser)
	upper.Email = strPtr("Someone+PSY-Stage-User@Example.com")
	assert.NoError(t, checkAccount(RoleUser, upper, validAnchor()), "the address is matched without case")
}

// Each role's verified rule: a verified role refuses an unverified address,
// and the unverified role refuses a verified one, naming the restore command.
// checkIdentity ignores the state either way.
func TestCheckAccount_PerRoleVerifiedRule(t *testing.T) {
	for _, role := range Roles() {
		account := validAccount(role)
		account.EmailVerified = !testAccounts[role].Verified
		anchor := validAnchor()
		if role == anchorRole {
			anchor = account
			anchor.ID = 5
		}
		err := checkAccount(role, account, anchor)
		require.Error(t, err, role)
		if role == RoleUnverified {
			assert.Contains(t, err.Error(), "requires an unverified one")
			assert.Contains(t, err.Error(), CreateCommand(RoleUnverified))
		} else {
			assert.Contains(t, err.Error(), "unverified address")
		}
		if role != anchorRole {
			assert.NoError(t, checkIdentity(role, account, anchor), "identity holds whatever the state: %s", role)
		}
	}

	inactive := validAccount(RoleUnverified)
	inactive.IsActive = false
	assert.Error(t, checkAccount(RoleUnverified, inactive, validAnchor()))
	assert.NoError(t, checkIdentity(RoleUnverified, inactive, validAnchor()))
}

// The tags of the roles are near each other: user's tag is a prefix of
// user2's. Each role accepts only its own tag.
func TestCheckAccount_RefusesAnotherRolesAccount(t *testing.T) {
	for _, role := range nonAnchorRoles() {
		for _, other := range nonAnchorRoles() {
			if other == role {
				continue
			}
			account := validAccount(other)
			account.EmailVerified = testAccounts[role].Verified
			err := checkIdentity(role, account, validAnchor())
			require.Error(t, err, "%s accepted %s's account", role, other)
			assert.Contains(t, err.Error(), "mailbox")
		}
	}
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
// stranger's account; only the admin account's own mailbox is accepted, for
// every role.
func TestCheckAccount_RefusesTaggedAccountAtAnotherMailbox(t *testing.T) {
	for _, role := range nonAnchorRoles() {
		tag := testAccounts[role].Tag
		for _, email := range []string{
			"stranger" + tag + "@example.com",
			"someone" + tag + "@stranger.example",
			"someone" + tag + "@example.com.stranger.example",
			"xsomeone" + tag + "@example.com",
		} {
			u := validAccount(role)
			u.Email = strPtr(email)
			err := checkAccount(role, u, validAnchor())
			require.Error(t, err, email)
			assert.Contains(t, err.Error(), "mailbox")
		}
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
	for _, role := range nonAnchorRoles() {
		promoted := validAccount(role)
		promoted.IsAdmin = true
		assert.Error(t, checkAccount(role, promoted, validAnchor()), "the %s role never acts as an admin", role)
	}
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

	_, _, _, err := findAccounts(conn, RoleUser)
	require.Error(t, err, "no admin anchor yet")

	for _, role := range Roles() {
		create("stranger"+testAccounts[role].Tag+"@stranger.example", false)
	}
	_, _, _, err = findAccounts(conn, RoleUser)
	require.Error(t, err, "a tagged sign-up without the admin flag is no anchor")

	anchor := create("someone+psy-stage-admin@example.com", true)
	for _, role := range nonAnchorRoles() {
		got, _, address, err := findAccounts(conn, role)
		require.NoError(t, err, "a role with no account yet is not a lookup failure: %s", role)
		assert.Nil(t, got, "a stranger's tagged sign-up is never chosen: %s", role)
		assert.Equal(t, "someone"+testAccounts[role].Tag+"@example.com", address)
		_, err = ResolveAccount(conn, role)
		require.Error(t, err, "the anchor's mailbox has no %s account yet", role)
		found, _, err := FindManagedAccount(conn, role)
		require.NoError(t, err)
		assert.Nil(t, found)
	}

	user := create("someone+psy-stage-user@example.com", false)
	got, gotAnchor, _, err := findAccounts(conn, RoleUser)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
	assert.Equal(t, anchor.ID, gotAnchor.ID)
	require.NoError(t, checkAccount(RoleUser, got, gotAnchor))
	resolved, err := ResolveAccount(conn, RoleUser)
	require.NoError(t, err)
	assert.Equal(t, user.ID, resolved.ID)

	user2 := create("someone+psy-stage-user2@example.com", false)
	resolved, err = ResolveAccount(conn, RoleUser2)
	require.NoError(t, err)
	assert.Equal(t, user2.ID, resolved.ID, "user2 is its own account, not user's")

	unverified := create("someone+psy-stage-unverified@example.com", false)
	_, err = ResolveAccount(conn, RoleUnverified)
	require.Error(t, err, "a verified address is refused for the unverified role")
	assert.Contains(t, err.Error(), CreateCommand(RoleUnverified))
	found, _, err := FindManagedAccount(conn, RoleUnverified)
	require.NoError(t, err, "FindManagedAccount checks identity, not state")
	assert.Equal(t, unverified.ID, found.ID)
	require.NoError(t, conn.Model(unverified).Update("email_verified", false).Error)
	resolved, err = ResolveAccount(conn, RoleUnverified)
	require.NoError(t, err)
	assert.Equal(t, unverified.ID, resolved.ID)

	got, gotAnchor, _, err = findAccounts(conn, anchorRole)
	require.NoError(t, err)
	assert.Equal(t, anchor.ID, got.ID)
	assert.Equal(t, anchor.ID, gotAnchor.ID)

	_, _, _, err = findAccounts(conn, "owner")
	require.Error(t, err, "a role off the allowlist is refused before any lookup")
	_, _, err = FindManagedAccount(conn, "owner")
	require.Error(t, err)

	// A flagged account at the right address is refused by FindManagedAccount too.
	require.NoError(t, conn.Model(user2).Update("is_admin", true).Error)
	_, _, err = FindManagedAccount(conn, RoleUser2)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is_admin")
	require.NoError(t, conn.Model(user2).Update("is_admin", false).Error)

	deletedAt := time.Now()
	require.NoError(t, conn.Model(anchor).Updates(map[string]any{"is_active": false, "deleted_at": deletedAt}).Error)
	got, gotAnchor, _, err = findAccounts(conn, anchorRole)
	require.NoError(t, err, "a soft-deleted anchor is still found")
	assert.Error(t, checkAccount(anchorRole, got, gotAnchor), "and then refused")
	_, err = ResolveAccount(conn, anchorRole)
	assert.Error(t, err)

	create("other+psy-stage-admin@example.org", true)
	for _, role := range Roles() {
		_, _, _, err = findAccounts(conn, role)
		require.Error(t, err, "two admin-flagged anchors are ambiguous: %s", role)
		assert.Contains(t, err.Error(), "more than one")
		_, _, err = FindManagedAccount(conn, role)
		require.Error(t, err)
	}
}
