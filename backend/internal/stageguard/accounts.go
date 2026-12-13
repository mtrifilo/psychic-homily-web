package stageguard

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
)

// The roles, each naming exactly one stage test account.
const (
	RoleUser       = "user"
	RoleAdmin      = "admin"
	RoleUser2      = "user2"
	RoleUnverified = "unverified"
)

// TestAccount is one entry of the allowlist: the plus-tag that ends the
// account's local part and the state the account must be in.
type TestAccount struct {
	Tag   string
	Admin bool
	// Verified is the email_verified value the role requires. The unverified
	// role exists to show what a person with an unverified address sees, so
	// for it a verified address is as wrong as an unverified one is for the
	// others.
	Verified bool
	// Creatable roles may be registered, and restored to their required
	// state, by a command. The others were made by hand, and no command sets
	// the admin flag.
	Creatable bool
}

// anchorRole names the account every other test account is pinned to. Stage
// accepts public sign-ups, so anyone can register an address carrying a tag;
// only someone with database access can set the admin flag. The admin account
// is therefore the one found by its tag plus the flag, and every other test
// account must be the same mailbox with its own tag in place of the admin
// tag. No address is written in this code.
const anchorRole = RoleAdmin

// testAccounts is the whole allowlist and the one table of per-role rules. A
// role names exactly one stage test account, recognised by the plus-tag that
// ends its local part. No tag may be a suffix of another, so an address
// carries at most one role's tag.
//
// The stage driver keeps a copy of the Admin, Verified and Creatable columns
// (ROLE_ACCOUNTS in frontend/stage-verify/signin.ts), and a driver test reads
// this table as text: keep one entry per line with Tag, Admin and Verified
// spelled out in that order, then Creatable only when it is true.
var testAccounts = map[string]TestAccount{
	RoleUser:       {Tag: "+psy-stage-user", Admin: false, Verified: true},
	anchorRole:     {Tag: "+psy-stage-admin", Admin: true, Verified: true},
	RoleUser2:      {Tag: "+psy-stage-user2", Admin: false, Verified: true, Creatable: true},
	RoleUnverified: {Tag: "+psy-stage-unverified", Admin: false, Verified: false, Creatable: true},
}

// Roles returns every allowed role, sorted.
func Roles() []string {
	return slices.Sorted(maps.Keys(testAccounts))
}

// AccountFor returns the allowlist entry for role, or an error naming the
// allowed roles.
func AccountFor(role string) (TestAccount, error) {
	acct, ok := testAccounts[role]
	if !ok {
		return TestAccount{}, fmt.Errorf("role %q is not allowed: use one of %s", role, strings.Join(Roles(), ", "))
	}
	return acct, nil
}

// CreateCommand is the command that creates a creatable role's account, or
// puts it back into the state the role requires.
func CreateCommand(role string) string {
	return "go run ./cmd/stage-sign-in-link create --role " + role + " --confirm"
}

// VerifyHint is the next step for a verified creatable role whose address is
// not verified yet. No command verifies an address, and stage accepts public
// sign-ups, so the account is verified only when create registered it in
// front of the operator or the owner says so.
const VerifyHint = "verify it only if create registered it in front of you, or the owner says to, by following the verification email stage sent to its tag; otherwise tell the owner (psy-stage-verify skill, The test accounts)"

// splitTagged splits a lower-cased address whose local part ends with tag into
// the mailbox's base local part and its domain. ok is false for any other
// address, including one with a quote or a second '@' in the local part, which
// could move where the tag appears to sit.
func splitTagged(email, tag string) (base, domain string, ok bool) {
	email = strings.ToLower(email)
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return "", "", false
	}
	local, domain := email[:at], email[at+1:]
	if strings.ContainsAny(local, "\"@") || !strings.HasSuffix(local, tag) || len(local) == len(tag) {
		return "", "", false
	}
	return strings.TrimSuffix(local, tag), domain, true
}

// addressFor is the lower-cased address of role's account: the anchor's
// mailbox with role's tag in place of the anchor's.
func addressFor(role string, anchor *authm.User) (string, error) {
	acct, err := AccountFor(role)
	if err != nil {
		return "", err
	}
	if anchor == nil || anchor.Email == nil {
		return "", errors.New("no admin test account to pin to")
	}
	base, domain, ok := splitTagged(*anchor.Email, testAccounts[anchorRole].Tag)
	if !ok {
		return "", fmt.Errorf("account %d is not the admin test account: its address does not end with the %s@ tag", anchor.ID, testAccounts[anchorRole].Tag)
	}
	return base + acct.Tag + "@" + domain, nil
}

// checkIdentity decides whether account is role's stage test account, given
// anchor, the admin test account. Every condition must hold:
//   - role is on the allowlist;
//   - anchor carries the admin tag and the admin flag;
//   - account's address is the anchor's mailbox with role's tag (for the admin
//     role, account is the anchor itself);
//   - the admin flag matches the role, so no other role ever acts as an
//     admin.
//
// It says nothing about the account's state; checkAccount adds that.
func checkIdentity(role string, account, anchor *authm.User) error {
	acct, err := AccountFor(role)
	if err != nil {
		return err
	}
	if anchor == nil || !anchor.IsAdmin {
		return errors.New("the admin test account is missing or does not have the admin flag")
	}
	want, err := addressFor(role, anchor)
	if err != nil {
		return err
	}
	if account == nil || account.Email == nil {
		return errors.New("no account to check")
	}
	if !authm.SameEmailIdentity(*account.Email, want) {
		return fmt.Errorf("account %d is not the %s test account: its address is not the admin test account's mailbox with the %s@ tag", account.ID, role, acct.Tag)
	}
	if account.IsAdmin != acct.Admin {
		return fmt.Errorf("account %d has is_admin=%t, but the %s role requires is_admin=%t", account.ID, account.IsAdmin, role, acct.Admin)
	}
	return nil
}

// checkAccount is the one rule that decides whether a command may act as
// role's account: checkIdentity, then the state the role requires:
//   - email_verified equals the role's Verified (for a verified role, as the
//     product's own link sender requires; for the unverified role, because
//     the state it exists to show is gone once the address is verified);
//   - the account may sign in (authm.User.CanSignIn).
func checkAccount(role string, account, anchor *authm.User) error {
	if err := checkIdentity(role, account, anchor); err != nil {
		return err
	}
	acct := testAccounts[role]
	if account.EmailVerified != acct.Verified {
		if acct.Verified && acct.Creatable {
			return fmt.Errorf("account %d has an unverified address; %s", account.ID, VerifyHint)
		}
		if acct.Verified {
			return fmt.Errorf("account %d has an unverified address", account.ID)
		}
		return fmt.Errorf("account %d has a verified address, but the %s role requires an unverified one; restore it with: %s",
			account.ID, role, CreateCommand(role))
	}
	if !account.CanSignIn() {
		return fmt.Errorf("account %d may not sign in (inactive or deleted)", account.ID)
	}
	return nil
}

// findAccounts returns role's account, the anchor it is pinned to (see
// anchorRole) and the address role's account must have. The anchor is the one
// admin-flagged account carrying the admin tag, so a public sign-up with that
// tag can neither be chosen nor block the lookup. Role's account is then
// looked up by that exact address; account is nil when no account has it yet.
// No anchor and more than one match are refusals: the lookup never chooses
// between accounts. Soft-deleted rows are included, so the checks refuse them
// instead of the lookup hiding them.
func findAccounts(conn *gorm.DB, role string) (account, anchor *authm.User, address string, err error) {
	if _, err := AccountFor(role); err != nil {
		return nil, nil, "", err
	}
	anchorTag := testAccounts[anchorRole].Tag + "@"
	anchorWhat := "admin-flagged account carrying the " + anchorTag + " tag"
	anchor, err = atMostOne(conn.Where("strpos(lower(email), ?) > 0 AND is_admin", anchorTag), anchorWhat)
	if err != nil {
		return nil, nil, "", err
	}
	if anchor == nil {
		return nil, nil, "", fmt.Errorf("refusing: no stage %s", anchorWhat)
	}
	address, err = addressFor(role, anchor)
	if err != nil {
		return nil, nil, "", fmt.Errorf("refusing: %w", err)
	}
	if role == anchorRole {
		return anchor, anchor, address, nil
	}
	account, err = atMostOne(conn.Where(authm.EmailIdentityWhere, address), accountWhat(role))
	if err != nil {
		return nil, nil, "", err
	}
	return account, anchor, address, nil
}

// accountWhat names role's account in a refusal, by tag, never by address.
func accountWhat(role string) string {
	return "account at the admin test account's mailbox with the " + testAccounts[role].Tag + "@ tag"
}

// atMostOne runs query against users and returns its only row, or nil when it
// matched none; what names the row in a refusal.
func atMostOne(query *gorm.DB, what string) (*authm.User, error) {
	var users []authm.User
	if err := query.Limit(2).Find(&users).Error; err != nil {
		return nil, fmt.Errorf("look up the %s: %w", what, err)
	}
	switch len(users) {
	case 0:
		return nil, nil
	case 1:
		return &users[0], nil
	default:
		return nil, fmt.Errorf("refusing: more than one stage %s", what)
	}
}

// ResolveAccount finds role's account and checks it in one step: the account
// a command may act as, or a refusal.
func ResolveAccount(conn *gorm.DB, role string) (*authm.User, error) {
	account, anchor, _, err := findAccounts(conn, role)
	if err != nil {
		return nil, err
	}
	if account == nil {
		if testAccounts[role].Creatable {
			return nil, fmt.Errorf("refusing: no stage %s; create it with: %s", accountWhat(role), CreateCommand(role))
		}
		return nil, fmt.Errorf("refusing: no stage %s", accountWhat(role))
	}
	// Identity first, then whether someone else holds the account, then its
	// state: a stranger's account is refused as one, never told how to fix
	// its state.
	if err := checkIdentity(role, account, anchor); err != nil {
		return nil, fmt.Errorf("refusing: %w", err)
	}
	if err := CheckCommandMade(conn, role, account); err != nil {
		return nil, err
	}
	if err := checkAccount(role, account, anchor); err != nil {
		return nil, fmt.Errorf("refusing: %w", err)
	}
	return account, nil
}

// CheckCommandMade refuses a creatable role's account that holds a passkey or
// a connected provider. create registers these accounts with a random
// password it never keeps, so they sign in only by link and hold neither;
// one that does was registered or taken over by someone else (stage accepts
// public sign-ups), and no command may act as it or adopt it. A password
// cannot be told apart this way, so a sign-up made before create first ran
// remains possible; the skill tells agents to follow a verification email
// only right after their own create registered the account.
func CheckCommandMade(conn *gorm.DB, role string, account *authm.User) error {
	if !testAccounts[role].Creatable {
		return nil
	}
	var passkeys, providers int64
	if err := conn.Table("webauthn_credentials").Where("user_id = ?", account.ID).Count(&passkeys).Error; err != nil {
		return fmt.Errorf("count account %d's passkeys: %w", account.ID, err)
	}
	if err := conn.Table("oauth_accounts").Where("user_id = ?", account.ID).Count(&providers).Error; err != nil {
		return fmt.Errorf("count account %d's connected providers: %w", account.ID, err)
	}
	if passkeys > 0 || providers > 0 {
		return fmt.Errorf("refusing: account %d (role=%s) holds %d passkeys and %d connected providers, which create never makes; someone else registered or took over this account, so tell the owner instead of using it",
			account.ID, role, passkeys, providers)
	}
	return nil
}

// FindManagedAccount finds role's account checked for identity alone
// (checkIdentity), not for its state, for a command that manages the account
// rather than acts as it: ending its sessions, or creating it and restoring
// its state. Never use it to act as an account; that is ResolveAccount.
// account is nil when no account has the address yet. The address is the
// owner's mailbox with role's tag: a caller may send it to stage's own API but
// never prints or logs it.
func FindManagedAccount(conn *gorm.DB, role string) (account *authm.User, address string, err error) {
	account, anchor, address, err := findAccounts(conn, role)
	if err != nil {
		return nil, "", err
	}
	if account != nil {
		if err := checkIdentity(role, account, anchor); err != nil {
			return nil, "", fmt.Errorf("refusing: %w", err)
		}
	}
	return account, address, nil
}
