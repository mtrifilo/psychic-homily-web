package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
)

const (
	// railwayEnvironment is the only Railway environment this tool reads. It is
	// passed to every Railway call, and checkTarget asserts that both services'
	// RAILWAY_ENVIRONMENT_NAME match it. The backend's own ENVIRONMENT is
	// checked separately against config.EnvStage.
	railwayEnvironment = "stage"

	// stageFrontendURL is the origin every link points at. The backend
	// service's FRONTEND_URL must equal it, so a link can never send a stage
	// token to another site.
	stageFrontendURL = "https://stage.psychichomily.com"

	// productionDatabaseHost is production's public database proxy. The tool
	// refuses this host on any port: a Railway proxy host is shared, and
	// refusing too much fails closed.
	productionDatabaseHost = "shuttle.proxy.rlwy.net"

	// maxLinkLifetime bounds the link. The token's own lifetime comes from the
	// backend (contracts.MagicLinkTokenTTL) and cannot be shortened from here,
	// so when that is longer than this the tool refuses rather than mint a
	// longer-lived credential.
	maxLinkLifetime = 15 * time.Minute
)

// testAccount is one entry of the allowlist: the plus-tag that ends the
// account's local part, and whether the account is an admin.
type testAccount struct {
	tag   string
	admin bool
}

// anchorRole names the account every other test account is pinned to. Stage
// accepts public sign-ups, so anyone can register an address carrying a tag;
// only someone with database access can set the admin flag. The admin account
// is therefore the one found by its tag plus the flag, and every other test
// account must be the same mailbox with its own tag in place of the admin
// tag. No address is written in this code.
const anchorRole = "admin"

// testAccounts is the whole allowlist. A role names exactly one stage test
// account, recognised by the plus-tag that ends its local part.
var testAccounts = map[string]testAccount{
	"user":     {tag: "+psy-stage-user", admin: false},
	anchorRole: {tag: "+psy-stage-admin", admin: true},
}

// accountFor returns the allowlist entry for role, or an error naming the
// allowed roles.
func accountFor(role string) (testAccount, error) {
	acct, ok := testAccounts[role]
	if !ok {
		return testAccount{}, fmt.Errorf("role %q is not allowed: use user or admin", role)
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
	acct, err := accountFor(role)
	if err != nil {
		return "", err
	}
	if anchor == nil || anchor.Email == nil {
		return "", errors.New("no admin test account to pin to")
	}
	base, domain, ok := splitTagged(*anchor.Email, testAccounts[anchorRole].tag)
	if !ok {
		return "", fmt.Errorf("account %d is not the admin test account: its address does not end with the %s@ tag", anchor.ID, testAccounts[anchorRole].tag)
	}
	return base + acct.tag + "@" + domain, nil
}

// mayMintFor is the one rule that decides whether a sign-in link may be minted
// for account under role, given anchor, the admin test account. Every
// condition must hold:
//   - role is on the allowlist;
//   - anchor carries the admin tag and the admin flag;
//   - account's address is the anchor's mailbox with role's tag (for the admin
//     role, account is the anchor itself);
//   - the admin flag matches the role, so the user role never signs in as an
//     admin;
//   - the address is verified, as the product's own link sender requires;
//   - the account may sign in (authm.User.CanSignIn).
func mayMintFor(role string, account, anchor *authm.User) error {
	acct, err := accountFor(role)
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
		return errors.New("no account to mint for")
	}
	if !authm.SameEmailIdentity(*account.Email, want) {
		return fmt.Errorf("account %d is not the %s test account: its address is not the admin test account's mailbox with the %s@ tag", account.ID, role, acct.tag)
	}
	if account.IsAdmin != acct.admin {
		return fmt.Errorf("account %d has is_admin=%t, but the %s role requires is_admin=%t", account.ID, account.IsAdmin, role, acct.admin)
	}
	if !account.EmailVerified {
		return fmt.Errorf("account %d has an unverified address", account.ID)
	}
	if !account.CanSignIn() {
		return fmt.Errorf("account %d may not sign in (inactive or deleted)", account.ID)
	}
	return nil
}

// target is what Railway reported for the environment the tool is about to
// use.
type target struct {
	// environment is the backend service's ENVIRONMENT variable.
	environment string
	// backendRailwayEnvironment and databaseRailwayEnvironment are each
	// service's RAILWAY_ENVIRONMENT_NAME. Every Railway call already names
	// the stage environment; checking what came back catches a CLI that
	// resolved a different one anyway.
	backendRailwayEnvironment  string
	databaseRailwayEnvironment string
	frontendURL                string
	// databaseURL is the database service's public URL, the one the tool
	// connects to.
	databaseURL string
	// backendDatabaseURL is the backend's own DATABASE_URL and
	// databasePrivateHost the database service's private host name. They must
	// agree, so the account the tool reads is in the database the stage
	// backend checks tokens against.
	backendDatabaseURL  string
	databasePrivateHost string
}

// checkTarget refuses anything but stage: the backend must call itself stage,
// both services must come from the stage Railway environment, links must
// point at the stage frontend, the database service must be the backend's
// database, and its public host must not be production's.
func checkTarget(t target) error {
	if t.environment != config.EnvStage {
		return fmt.Errorf("backend ENVIRONMENT is %q, not %q", t.environment, config.EnvStage)
	}
	if t.backendRailwayEnvironment != railwayEnvironment || t.databaseRailwayEnvironment != railwayEnvironment {
		return fmt.Errorf("railway reported environments %q (backend) and %q (database), not %q",
			t.backendRailwayEnvironment, t.databaseRailwayEnvironment, railwayEnvironment)
	}
	if t.frontendURL != stageFrontendURL {
		return fmt.Errorf("backend FRONTEND_URL is %q, not %q", t.frontendURL, stageFrontendURL)
	}
	backendHost, err := databaseHost(t.backendDatabaseURL)
	if err != nil {
		return fmt.Errorf("backend DATABASE_URL: %w", err)
	}
	if t.databasePrivateHost == "" || backendHost != strings.ToLower(t.databasePrivateHost) {
		return fmt.Errorf("the backend's database host %s is not the database service's %q", backendHost, t.databasePrivateHost)
	}
	host, err := databaseHost(t.databaseURL)
	if err != nil {
		return err
	}
	if host == productionDatabaseHost {
		return fmt.Errorf("database host %s is production's", host)
	}
	return nil
}

// databaseHost returns the lower-case host name of a database URL, without
// port or credentials.
func databaseHost(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", errors.New("database URL has no host")
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), nil
}

// databaseHostPort is host:port of a database URL, for printing the target.
// It never includes credentials.
func databaseHostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "<unparseable>"
	}
	return u.Host
}
