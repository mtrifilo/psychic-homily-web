package fills

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// Website is the link column that holds a page on any site.
const Website = "website"

// PlatformFields are the link columns that hold a page on one platform.
var PlatformFields = []string{"spotify", "bandcamp", "instagram", "facebook", "twitter", "youtube", "soundcloud"}

// LinkFields are all link columns.
var LinkFields = append([]string{Website}, PlatformFields...)

// BandcampOwn are Bandcamp's own subdomains.
var BandcampOwn = map[string]bool{"daily": true, "blog": true, "get": true, "help": true, "status": true, "api": true}

// ProfileHosts are the hosts that serve profiles. Another one of a platform can
// give a path another meaning: on.soundcloud.com/x is a short link, not user x.
var ProfileHosts = map[string]*regexp.Regexp{
	"spotify":    regexp.MustCompile(`^open\.spotify\.com$`),
	"bandcamp":   regexp.MustCompile(`^[^.]+\.bandcamp\.com$`),
	"instagram":  regexp.MustCompile(`^(www\.|m\.)?instagram\.com$`),
	"facebook":   regexp.MustCompile(`^((www|m|web|[a-z]{2}-[a-z]{2})\.)?facebook\.com$|^(www\.)?fb\.com$`),
	"twitter":    regexp.MustCompile(`^(www\.|m\.|mobile\.)?(twitter|x)\.com$`),
	"youtube":    regexp.MustCompile(`^(www\.|m\.)?youtube\.com$`),
	"soundcloud": regexp.MustCompile(`^(www\.|m\.)?soundcloud\.com$`),
}

// PlatformPages are pages of a platform itself in the place of a name, besides
// those that mbtool.AccountOf knows.
var PlatformPages = map[string]bool{
	"about": true, "ads": true, "business": true, "charts": true, "compose": true, "dialog": true, "direct": true, "download": true,
	"gaming": true, "help": true, "hashtags": true, "jobs": true, "legal": true, "logout": true, "marketplace": true, "me": true, "media": true,
	"messages": true, "notes": true, "notifications": true, "photo": true, "photos": true, "plugins": true, "popular": true, "profile": true, "policies": true, "press": true, "privacy": true, "settings": true,
	"signin": true, "signup": true, "stations": true, "stream": true, "t": true, "tags": true, "terms": true, "topic": true, "tos": true, "upload": true, "video": true, "videos": true, "web": true,
}

// PageAccount reads a link of ours or of theirs for whose page it is on, which
// for Bandcamp an album says as well. ok is false for a page of a platform that
// belongs to no account, such as a short link.
func PageAccount(link string) (a mbtool.Account, ok bool) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return a, false
	}
	host := strings.ToLower(u.Hostname())
	if utils.IsBandcampArtistHost(host) {
		link = "https://" + host
	}
	if a, ok = mbtool.AccountOf(link); !ok || a.Platform == "" {
		return a, ok
	}
	if !slices.ContainsFunc(PlatformFields, func(field string) bool { return ProfileHosts[field].MatchString(host) }) {
		return a, false
	}
	switch a.Platform {
	case "Bandcamp":
		return a, !BandcampOwn[a.ID]
	case "Instagram", "Facebook", "Twitter", "SoundCloud":
		return a, !PlatformPages[a.ID]
	}
	return a, true
}
