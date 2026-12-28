package mbreports

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	railwayProject     = "psychic-homily"
	railwayEnvironment = "production"
	railwayService     = "Postgres"
	addressKey         = "DATABASE_PUBLIC_URL"
	addressHostSuffix  = ".proxy.rlwy.net"
	railwayTimeout     = 2 * time.Minute
	idleInTransaction  = "30min"
)

// production is the checked address of the production database, with every
// session read-only and encrypted. The server's certificate is not checked, as
// in our other reads of this address. It lives in this process and in the
// environment of the program that gets it, never in an argument, a file or a
// message.
type production struct {
	address string
	// hidden are the strings that may not be shown.
	hidden []string
}

// String keeps the address out of anything printed by mistake.
func (production) String() string   { return "(the production address)" }
func (production) GoString() string { return "(the production address)" }

// readProduction asks the Railway CLI, in the checkout that is linked to the
// project. No error quotes what the CLI returned.
func readProduction(ctx context.Context, run runner, linkedDir string) (production, error) {
	ctx, cancel := context.WithTimeout(ctx, railwayTimeout)
	defer cancel()
	out, _, err := run(ctx, command{
		dir:  linkedDir,
		args: []string{"railway", "variables", "--json", "-s", railwayService, "-e", railwayEnvironment},
	})
	if err != nil {
		return production{}, fmt.Errorf("railway variables failed (%w); check 'railway whoami', and 'railway status' in %s", err, linkedDir)
	}
	var vars map[string]any
	if json.Unmarshal(out, &vars) != nil {
		return production{}, errors.New("railway variables did not return a JSON object")
	}
	if vars["RAILWAY_ENVIRONMENT_NAME"] != railwayEnvironment {
		return production{}, fmt.Errorf("railway did not report the environment %s", railwayEnvironment)
	}
	if vars["RAILWAY_PROJECT_NAME"] != railwayProject {
		return production{}, fmt.Errorf("railway did not report the project %s", railwayProject)
	}
	raw, _ := vars[addressKey].(string)
	return checkAddress(raw)
}

// checkAddress refuses every address but a plain one on Railway's public proxy.
func checkAddress(raw string) (production, error) {
	refuse := func(why string) (production, error) {
		return production{}, fmt.Errorf("%s %s; nothing was run", addressKey, why)
	}
	u, err := url.Parse(raw)
	if raw == "" || err != nil || strings.ContainsFunc(raw, unicode.IsSpace) || u.Fragment != "" || u.Opaque != "" ||
		u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return refuse("is not a plain postgres:// address")
	}
	if !strings.HasSuffix(u.Hostname(), addressHostSuffix) || strings.Contains(u.Host, ",") {
		return refuse("is not on " + addressHostSuffix[1:])
	}
	password, _ := u.User.Password()
	if password == "" {
		return refuse("has no password")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return refuse("carries settings that cannot be read")
	}
	for name, values := range query {
		if name != "sslmode" || len(values) != 1 || !slices.Contains([]string{"require", "verify-ca", "verify-full"}, values[0]) {
			return refuse("carries settings other than an encrypted sslmode")
		}
	}
	if !query.Has("sslmode") {
		query.Set("sslmode", "require")
	}
	query.Set("default_transaction_read_only", "on")
	// A program reads the copy inside a transaction. If this Mac sleeps then,
	// the server ends it, so that it cannot hold up a migration for hours.
	query.Set("idle_in_transaction_session_timeout", idleInTransaction)
	// The driver looks for these in the account's real home, whatever HOME says.
	for _, file := range []string{"passfile", "sslcert", "sslkey", "sslrootcert"} {
		query.Set(file, "")
	}
	u.RawQuery = query.Encode()
	return production{
		address: u.String(),
		hidden:  []string{u.String(), raw, u.Host, u.Hostname(), password, url.QueryEscape(password), url.PathEscape(password)},
	}, nil
}

// environment is all that a program is given: nothing of this process's own
// environment. home is an empty directory. No dry run uses the four secrets,
// but the configuration check refuses production without them (all but
// SESSION_SECRET), so each gets a random value.
func (p production) environment(home string) []string {
	env := []string{
		"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + home,
		"ENVIRONMENT=" + railwayEnvironment, "PGSSLMODE=require", "DATABASE_URL=" + p.address,
	}
	for _, name := range []string{"OAUTH_SECRET_KEY", "JWT_SECRET_KEY", "SESSION_SECRET", "INTERNAL_API_SECRET"} {
		var value [32]byte
		// It never fails: since Go 1.24 it ends the program instead.
		_, _ = rand.Read(value[:])
		env = append(env, name+"="+hex.EncodeToString(value[:]))
	}
	return env
}

var (
	anyAddress = regexp.MustCompile(`postgres(ql)?://\S+`)
	anyIP      = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}(:\d+)?\b|\[[0-9a-fA-F:.]+(%\w+)?\](:\d+)?|\b[0-9a-fA-F:]+::[0-9a-fA-F:.]*`)
)

// clean makes what a program printed fit to be kept: no part of the address,
// and no control characters.
func (p production) clean(raw []byte) string {
	text := strings.ToValidUTF8(string(raw), "?")
	hidden := slices.Clone(p.hidden)
	slices.SortFunc(hidden, func(a, b string) int { return len(b) - len(a) })
	for _, value := range hidden {
		if value != "" {
			text = strings.ReplaceAll(text, value, "[hidden]")
		}
	}
	text = anyIP.ReplaceAllString(anyAddress.ReplaceAllString(text, "[hidden]"), "[hidden]")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
}
