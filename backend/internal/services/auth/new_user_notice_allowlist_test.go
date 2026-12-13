package auth

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The Discord new-user notice announces an account once, from the one place
// that knows the account was created by the request it serves. A site that
// names NotifyNewUser anywhere else (a sign-in callback, an identity link, a
// session renewal) announces accounts that already existed.
//
// This test parses every non-test .go file under backend/ for selectors naming
// NotifyNewUser and fails when the set differs from the allowlist below. Like
// TestSessionMintsAreOnlyMadeByAuthenticationFactors it matches the name
// alone, so a method value is caught as surely as a call.
//
// What it does NOT do: follow calls (a new caller of a listed handler method
// is not reported), count calls (a listed function is one entry however many
// times it names the method), or check the gate inside a listed function. The
// handlers' behaviour tests cover the gate for the sign-up step and passkey
// sign-up. The Apple entry's gate is an age check on the account, an
// approximation of "created by this request".
//
// If you add a site, it must be a path that creates an account, and it must
// announce only an account this request created.
var newUserNoticeAllowlist = map[string]string{
	"internal/api/handlers/auth/auth.go:AuthHandler.RegisterHandler:NotifyNewUser":                    "password registration; every success inserts",
	"internal/api/handlers/auth/apple_auth.go:AppleAuthHandler.AppleCallbackHandler:NotifyNewUser":    "Apple sign-in; gated on the account's age",
	"internal/api/handlers/auth/oauth_signup.go:OAuthSignupHandler.FinishSignupHandler:NotifyNewUser": "provider sign-up step; gated on OAuthSignupCompletion.AccountCreated",
	"internal/api/handlers/auth/passkey.go:PasskeyHandler.FinishSignupHandler:NotifyNewUser":          "passkey sign-up; every success inserts",
}

func TestNewUserNoticeIsSentOnlyWhereAccountsAreCreated(t *testing.T) {
	backendRoot, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatalf("resolving backend root: %v", err)
	}

	found := map[string]bool{}
	fset := token.NewFileSet()
	walkErr := filepath.Walk(backendRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if name := info.Name(); name == "vendor" || name == "node_modules" || name == ".git" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		rel, relErr := filepath.Rel(backendRoot, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		for _, decl := range file.Decls {
			enclosing := "<file scope>"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				enclosing = funcDeclName(fn)
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "NotifyNewUser" {
					found[rel+":"+enclosing+":NotifyNewUser"] = true
				}
				return true
			})
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking %s: %v", backendRoot, walkErr)
	}
	if len(found) == 0 {
		t.Fatalf("no NotifyNewUser sites found under %s; the walk root is wrong", backendRoot)
	}

	var unknown, stale []string
	for site := range found {
		if _, ok := newUserNoticeAllowlist[site]; !ok {
			unknown = append(unknown, site)
		}
	}
	for site := range newUserNoticeAllowlist {
		if !found[site] {
			stale = append(stale, site)
		}
	}
	sort.Strings(unknown)
	sort.Strings(stale)
	for _, site := range unknown {
		t.Errorf("%s names NotifyNewUser and is not in newUserNoticeAllowlist.\n"+
			"Only a path that creates an account may announce one, and only an account\n"+
			"this request created; add the site with how it knows that.", site)
	}
	for _, site := range stale {
		t.Errorf("newUserNoticeAllowlist lists %s, which no longer names NotifyNewUser; remove the entry", site)
	}
}
