package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	authm "psychic-homily-backend/internal/models/auth"
)

const (
	// railwayEnvironment is the only Railway environment this tool reads. It is
	// passed to every Railway call, and checkTarget also asserts that the
	// variables it got back describe that environment.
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
	// backend (contracts.MagicLinkTokenTTL); the tool refuses to mint when that
	// is longer than this.
	maxLinkLifetime = 15 * time.Minute
)

// testAccount is one entry of the allowlist: the plus-tag that ends the
// account's local part, and whether the account is an admin.
type testAccount struct {
	tag   string
	admin bool
}

// testAccounts is the whole allowlist. A role names exactly one stage test
// account. Accounts are recognised by plus-tag, never by full address.
var testAccounts = map[string]testAccount{
	"user":  {tag: "+psy-stage-user", admin: false},
	"admin": {tag: "+psy-stage-admin", admin: true},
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

// lookupFragment is the lower-case substring that finds role's account in the
// users table. mayMintFor applies the full rule to whatever the lookup returns.
func (a testAccount) lookupFragment() string {
	return a.tag + "@"
}

// mayMintFor is the one rule that decides whether a sign-in link may be minted
// for u under role. Every condition must hold:
//   - role is on the allowlist;
//   - the address's local part ends with the role's plus-tag, and contains no
//     quote or second '@' that could move where the tag sits;
//   - the admin flag matches the role, so the user role never signs in as an
//     admin and the admin role only ever names an account someone with
//     database access promoted;
//   - the address is verified, as the product's own link sender requires;
//   - the account may sign in (authm.User.CanSignIn).
func mayMintFor(role string, u *authm.User) error {
	acct, err := accountFor(role)
	if err != nil {
		return err
	}
	if u == nil || u.Email == nil {
		return errors.New("no account to mint for")
	}
	email := strings.ToLower(*u.Email)
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return fmt.Errorf("account %d has no usable address", u.ID)
	}
	local := email[:at]
	if strings.ContainsAny(local, "\"@") || !strings.HasSuffix(local, acct.tag) {
		return fmt.Errorf("account %d is not the %s test account: its address does not end with the %s@ tag", u.ID, role, acct.tag)
	}
	if u.IsAdmin != acct.admin {
		return fmt.Errorf("account %d has is_admin=%t, but the %s role requires is_admin=%t", u.ID, u.IsAdmin, role, acct.admin)
	}
	if !u.EmailVerified {
		return fmt.Errorf("account %d has an unverified address", u.ID)
	}
	if !u.CanSignIn() {
		return fmt.Errorf("account %d may not sign in (inactive or deleted)", u.ID)
	}
	return nil
}

// target is what Railway reported for the environment the tool is about to
// use.
type target struct {
	// environment is the backend service's ENVIRONMENT variable.
	environment string
	// backendRailwayEnvironment and databaseRailwayEnvironment are each
	// service's RAILWAY_ENVIRONMENT_NAME.
	backendRailwayEnvironment  string
	databaseRailwayEnvironment string
	frontendURL                string
	databaseURL                string
}

// checkTarget refuses anything but stage: the backend must call itself stage,
// both services must come from the stage Railway environment, links must
// point at the stage frontend, and the database must not be production's.
func checkTarget(t target) error {
	if t.environment != railwayEnvironment {
		return fmt.Errorf("backend ENVIRONMENT is %q, not %q", t.environment, railwayEnvironment)
	}
	if t.backendRailwayEnvironment != railwayEnvironment || t.databaseRailwayEnvironment != railwayEnvironment {
		return fmt.Errorf("railway reported environments %q (backend) and %q (database), not %q",
			t.backendRailwayEnvironment, t.databaseRailwayEnvironment, railwayEnvironment)
	}
	if t.frontendURL != stageFrontendURL {
		return fmt.Errorf("backend FRONTEND_URL is %q, not %q", t.frontendURL, stageFrontendURL)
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
