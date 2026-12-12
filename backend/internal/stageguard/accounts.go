package stageguard

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
)

// The two roles, each naming exactly one stage test account.
const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

// TestAccount is one entry of the allowlist: the plus-tag that ends the
// account's local part, and whether the account is an admin.
type TestAccount struct {
	Tag   string
	Admin bool
}

// anchorRole names the account every other test account is pinned to. Stage
// accepts public sign-ups, so anyone can register an address carrying a tag;
// only someone with database access can set the admin flag. The admin account
// is therefore the one found by its tag plus the flag, and every other test
// account must be the same mailbox with its own tag in place of the admin
// tag. No address is written in this code.
const anchorRole = RoleAdmin

// testAccounts is the whole allowlist. A role names exactly one stage test
// account, recognised by the plus-tag that ends its local part.
var testAccounts = map[string]TestAccount{
	RoleUser:   {Tag: "+psy-stage-user", Admin: false},
	anchorRole: {Tag: "+psy-stage-admin", Admin: true},
}

// AccountFor returns the allowlist entry for role, or an error naming the
// allowed roles.
func AccountFor(role string) (TestAccount, error) {
	acct, ok := testAccounts[role]
	if !ok {
		return TestAccount{}, fmt.Errorf("role %q is not allowed: use user or admin", role)
	}
	return acct, nil
}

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

// checkAccount is the one rule that decides whether account is role's stage
// test account, given anchor, the admin test account. Every condition must
// hold:
//   - role is on the allowlist;
//   - anchor carries the admin tag and the admin flag;
//   - account's address is the anchor's mailbox with role's tag (for the admin
//     role, account is the anchor itself);
//   - the admin flag matches the role, so the user role never acts as an
//     admin;
//   - the address is verified, as the product's own link sender requires;
//   - the account may sign in (authm.User.CanSignIn).
func checkAccount(role string, account, anchor *authm.User) error {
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
	if !account.EmailVerified {
		return fmt.Errorf("account %d has an unverified address", account.ID)
	}
	if !account.CanSignIn() {
		return fmt.Errorf("account %d may not sign in (inactive or deleted)", account.ID)
	}
	return nil
}

// findAccounts returns role's account and the anchor it is pinned to (see
// anchorRole). The anchor is the one admin-flagged account carrying the admin
// tag, so a public sign-up with that tag can neither be chosen nor block the
// lookup. Role's account is then looked up by the exact address checkAccount
// requires. No match and more than one match are both refusals: the lookup
// never chooses between accounts. Soft-deleted rows are included, so
// checkAccount refuses them instead of the lookup hiding them.
func findAccounts(conn *gorm.DB, role string) (account, anchor *authm.User, err error) {
	if _, err := AccountFor(role); err != nil {
		return nil, nil, err
	}
	anchorTag := testAccounts[anchorRole].Tag + "@"
	anchor, err = exactlyOne(conn.Where("strpos(lower(email), ?) > 0 AND is_admin", anchorTag),
		"admin-flagged account carrying the "+anchorTag+" tag")
	if err != nil {
		return nil, nil, err
	}
	if role == anchorRole {
		return anchor, anchor, nil
	}
	address, err := addressFor(role, anchor)
	if err != nil {
		return nil, nil, fmt.Errorf("refusing: %w", err)
	}
	account, err = exactlyOne(conn.Where(authm.EmailIdentityWhere, address),
		"account at the admin test account's mailbox with the "+testAccounts[role].Tag+"@ tag")
	if err != nil {
		return nil, nil, err
	}
	return account, anchor, nil
}

// exactlyOne runs query against users and returns its only row; what names
// the row in a refusal.
func exactlyOne(query *gorm.DB, what string) (*authm.User, error) {
	var users []authm.User
	if err := query.Limit(2).Find(&users).Error; err != nil {
		return nil, fmt.Errorf("look up the %s: %w", what, err)
	}
	switch len(users) {
	case 0:
		return nil, fmt.Errorf("refusing: no stage %s", what)
	case 1:
		return &users[0], nil
	default:
		return nil, fmt.Errorf("refusing: more than one stage %s", what)
	}
}

// ResolveAccount finds role's account and checks it in one step: the account
// a command may act for, or a refusal.
func ResolveAccount(conn *gorm.DB, role string) (*authm.User, error) {
	account, anchor, err := findAccounts(conn, role)
	if err != nil {
		return nil, err
	}
	if err := checkAccount(role, account, anchor); err != nil {
		return nil, fmt.Errorf("refusing: %w", err)
	}
	return account, nil
}
