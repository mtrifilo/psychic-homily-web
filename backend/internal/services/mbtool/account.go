package mbtool

import (
	"net/url"
	"strings"
)

// Account is what a web link identifies. Two links with an equal account are
// the same page, however they are spelled.
type Account struct {
	// Platform is empty for a link to any other site. Accounts of one artist
	// on one platform can be compared; other sites cannot.
	Platform string
	ID       string
}

// notAnAccount lists first path segments that name a page and no account.
var notAnAccount = map[string]bool{
	"p": true, "reel": true, "reels": true, "explore": true, "stories": true,
	"i": true, "intent": true, "home": true, "search": true, "share": true, "sharer": true, "hashtag": true,
	"events": true, "groups": true, "pages": true, "people": true, "profile.php": true, "permalink.php": true, "story.php": true,
	"login": true, "login.php": true, "accounts": true, "pg": true,
	"watch": true, "playlist": true, "results": true, "embed": true, "discover": true, "you": true,
}

// AccountOf reads a web link. ok is false for one that identifies nobody: it is
// no web address, or it leads to a post, an album or a platform's front page.
func AccountOf(raw string) (a Account, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.Contains(u.Hostname(), ".") {
		return Account{}, false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	segments := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	on := func(domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }

	switch {
	case on("bandcamp.com"):
		name := strings.TrimSuffix(host, ".bandcamp.com")
		if host == "bandcamp.com" || len(segments) > 1 || (len(segments) == 1 && segments[0] != "music") {
			return Account{}, false
		}
		return Account{Platform: "Bandcamp", ID: name}, true
	case on("spotify.com"):
		if len(segments) > 0 && (strings.HasPrefix(segments[0], "intl-") || segments[0] == "embed") {
			segments = segments[1:]
		}
		if len(segments) < 2 || segments[0] != "artist" {
			return Account{}, false
		}
		// The id is case-sensitive.
		return Account{Platform: "Spotify", ID: segments[1]}, true
	case on("youtube.com"), on("youtu.be"):
		// A channel has an id, a handle and older names, and none of them shows
		// that another is a different channel. YouTube Music makes channels itself.
		if len(segments) == 0 || notAnAccount[strings.ToLower(segments[0])] || on("youtu.be") || on("music.youtube.com") {
			return Account{}, false
		}
		kind := strings.ToLower(segments[0])
		switch {
		case strings.HasPrefix(kind, "@"):
			return Account{Platform: "YouTube handle", ID: kind}, true
		case len(segments) > 1 && kind == "channel":
			return Account{Platform: "YouTube channel", ID: segments[1]}, true
		case len(segments) > 1 && (kind == "user" || kind == "c"):
			return Account{Platform: "YouTube " + kind, ID: strings.ToLower(segments[1])}, true
		}
		return Account{}, false
	}
	for platform, domains := range map[string][]string{
		"Instagram": {"instagram.com"}, "Facebook": {"facebook.com", "fb.com"}, "Twitter": {"twitter.com", "x.com"}, "SoundCloud": {"soundcloud.com"},
	} {
		for _, domain := range domains {
			if !on(domain) {
				continue
			}
			if platform == "Facebook" && len(segments) > 1 && segments[0] == "pg" {
				segments = segments[1:]
			}
			if len(segments) == 0 || notAnAccount[strings.ToLower(segments[0])] {
				return Account{}, false
			}
			return Account{Platform: platform, ID: strings.ToLower(strings.TrimPrefix(segments[0], "@"))}, true
		}
	}
	// The query can be what tells two pages of a site apart.
	query := u.Query()
	for name := range query {
		if strings.HasPrefix(name, "utm_") || name == "fbclid" || name == "gclid" || name == "igshid" {
			query.Del(name)
		}
	}
	return Account{ID: strings.ToLower(host+"/"+strings.Join(segments, "/")) + "?" + query.Encode()}, true
}
