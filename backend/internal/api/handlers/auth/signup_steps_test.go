package auth

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/internal/services/signupsteps"
)

func TestSignUpSource(t *testing.T) {
	for raw, want := range map[string]signupsteps.Source{
		"/shows/some-band":              signupsteps.SourceShow,
		"/shows/some-band?ref=x#venue":  signupsteps.SourceShow,
		"/%73hows/some-band":            signupsteps.SourceShow,
		"/shows?city=phoenix":           signupsteps.SourceOther,
		"/venues/the-room":              signupsteps.SourceVenue,
		"/":                             signupsteps.SourceHome,
		"/?city=phoenix":                signupsteps.SourceHome,
		"/?oauth_link=connected":        signupsteps.SourceHome,
		"":                              signupsteps.SourceUnknown,
		"show":                          signupsteps.SourceUnknown,
		"/auth":                         signupsteps.SourceUnknown,
		"//evil.example/shows/x":        signupsteps.SourceUnknown,
		"https://evil.example/shows/x":  signupsteps.SourceUnknown,
		"/artists/../shows/x":           signupsteps.SourceUnknown,
		"/shows/%zz":                    signupsteps.SourceUnknown,
		"/shows/a b":                    signupsteps.SourceUnknown,
		"/'; DROP TABLE users;--/shows": signupsteps.SourceUnknown,
	} {
		assert.Equal(t, want, signUpSource(raw), "returnTo %q", raw)
	}
}

// What a Google start names reaches its callback: the home page as itself,
// and nothing, a refused value or a re-authentication as no page at all.
func TestOAuthReturnTo_PromptPathSurvivesTheCookie(t *testing.T) {
	for query, want := range map[string]string{
		"returnTo=" + url.QueryEscape("/shows/x"): "/shows/x",
		"returnTo=" + url.QueryEscape("/"):        "/",
		"returnTo=" + url.QueryEscape("//evil"):   "",
		"":                                        "",
		"returnTo=" + url.QueryEscape("/") + "&reason=" + oauthReauthReasons[0]: "",
	} {
		resp := startSignIn(query)
		returnTo := noOAuthReturnTo
		if cookie := findCookie(resp, oauthReturnToCookieName); cookie != nil {
			returnTo = decodeOAuthReturnTo(cookie.Value)
		}
		assert.Equal(t, want, returnTo.promptPath(), "start query %q", query)
	}
}
