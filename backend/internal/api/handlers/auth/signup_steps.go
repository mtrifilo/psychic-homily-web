package auth

import (
	"net/url"
	"strings"

	"psychic-homily-backend/internal/services/signupsteps"
)

// signupStepCounts gives a handler the recorder its sign-up steps are counted
// on. The recorder never fails or delays a request, and until SetSignupSteps
// is called there is none and nothing is counted.
type signupStepCounts struct {
	signupSteps *signupsteps.Recorder
}

// SetSignupSteps sets the recorder this handler counts sign-up steps on.
func (c *signupStepCounts) SetSignupSteps(recorder *signupsteps.Recorder) {
	c.signupSteps = recorder
}

// signUpSource is the kind of page raw, a sign-up's returnTo, names. The value
// a request carried goes no further than this: the result is always one of the
// signupsteps sources.
//
// A destination sanitizeOAuthReturnTo refuses is unknown, as is none at all.
// That function answers the site root for both, so the root is home only when
// raw itself names it.
func signUpSource(raw string) signupsteps.Source {
	path := sanitizeOAuthReturnTo(raw)
	if path == oauthReturnToFallback && urlPathPart(raw) != oauthReturnToFallback {
		return signupsteps.SourceUnknown
	}
	decoded, err := url.PathUnescape(urlPathPart(path))
	if err != nil {
		return signupsteps.SourceUnknown
	}
	return signupsteps.SourceOfPath(decoded)
}

// urlPathPart is raw up to its query string or fragment.
func urlPathPart(raw string) string {
	if end := strings.IndexAny(raw, "?#"); end >= 0 {
		return raw[:end]
	}
	return raw
}
