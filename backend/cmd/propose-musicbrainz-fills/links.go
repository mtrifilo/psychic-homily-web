package main

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/enrich"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

const website = "website"

// platformFields are the link columns that hold a page on one platform.
var platformFields = []string{"spotify", "bandcamp", "instagram", "facebook", "twitter", "youtube", "soundcloud"}

const officialHomepage = "official homepage"

// ownPage lists the kinds of MusicBrainz link that lead to the artist's own
// page on a platform. Others, such as "fanpage" and "interview", lead to a page
// about the artist.
var ownPage = map[string]bool{
	officialHomepage: true, "social network": true, "bandcamp": true, "soundcloud": true, "youtube": true, "video channel": true,
	"free streaming": true, "streaming": true, "purchase for download": true, "download for free": true,
}

// theirLink is one web link of a MusicBrainz artist that belongs in a column.
type theirLink struct {
	raw           string
	ended, shared bool
	// page is the address of the page in our form, whatever the kind of the link,
	// or empty when it cannot be read.
	page string
	// value is what the column could hold, or empty with the reason in why.
	value, why string
	// otherKind is set when the kind of the link does not say that it leads to the
	// artist's own page. Such a link has no value.
	otherKind bool
}

// linksByField sorts a MusicBrainz artist's links into our columns. Links that
// no column is for are left out.
func linksByField(theirs *mbdump.Artist) map[string][]theirLink {
	byField := map[string][]theirLink{}
	for _, link := range theirs.URLs {
		field, notOwn := fieldOf(link)
		if field == "" {
			continue
		}
		l := theirLink{raw: link.URL, ended: link.Ended, shared: link.Shared, otherKind: notOwn != ""}
		if field == website {
			l.page, l.why = homepage(link)
		} else {
			l.page, l.why = profile(field, link.URL)
		}
		if l.page != "" {
			if err := fills.CheckLink(field, l.page); err != nil {
				l.page, l.why = "", err.Error()
			}
		}
		if l.otherKind {
			l.why = notOwn
		} else {
			l.value = l.page
		}
		byField[field] = append(byField[field], l)
	}
	return byField
}

// fieldOf names the column a link belongs in, or "" for none. notOwn says why it
// does not count as the artist's own page, or is empty.
func fieldOf(link mbdump.ArtistURL) (field, notOwn string) {
	u, err := url.Parse(strings.TrimSpace(link.URL))
	if err == nil && u.Hostname() != "" {
		host := (&url.URL{Scheme: "https", Host: u.Host}).String()
		for _, field := range platformFields {
			if utils.ValidateSocialHost(field, field, host) == nil {
				switch {
				case strings.HasSuffix("."+strings.ToLower(u.Hostname()), ".music.youtube.com"):
					return field, "YouTube Music makes a channel for every artist by itself"
				case !ownPage[link.Relation]:
					return field, fmt.Sprintf("MusicBrainz has it as %q", link.Relation)
				}
				return field, ""
			}
		}
	}
	if link.Relation == officialHomepage {
		return website, ""
	}
	return "", ""
}

// homepage reads an official homepage. It takes the addresses that the artist
// links job takes, but stores them otherwise. That job made every address https,
// which a site may not answer, and dropped a query, a port and a last slash,
// which can lead to another page. Here the address stays as MusicBrainz has it.
// One with a query, a fragment or a user name is refused, and so are an archived
// copy and, by fills.CheckLink, a port and a host that is no public name.
func homepage(link mbdump.ArtistURL) (value, why string) {
	u, ok := enrich.OfficialHomepage(link.Relation, link.URL)
	switch {
	case !ok:
		return "", "not an address the artist links job takes as a homepage"
	case u.User != nil:
		return "", "it carries a user name"
	case strings.HasSuffix("."+strings.ToLower(u.Hostname()), ".archive.org") && strings.HasPrefix(u.Path, "/web/"):
		return "", "it is an archived copy of a page"
	case u.RawQuery != "" || u.Fragment != "":
		return "", "it has a query or a fragment"
	}
	path := u.EscapedPath()
	if path == "/" {
		path = ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + path, ""
}

// names holds the form of a name on each platform, and what goes before it.
// A name in another form is refused, since it can be a page of the platform.
var names = map[string]struct {
	form *regexp.Regexp
	base string
}{
	"spotify":    {regexp.MustCompile(`^[0-9A-Za-z]{22}$`), "https://open.spotify.com/artist/"},
	"facebook":   {regexp.MustCompile(`^[0-9A-Za-z._-]+$`), "https://facebook.com/"},
	"twitter":    {regexp.MustCompile(`^[0-9A-Za-z_]{1,15}$`), "https://twitter.com/"},
	"soundcloud": {regexp.MustCompile(`^[0-9A-Za-z_-]+$`), "https://soundcloud.com/"},
}

var (
	bandcampName = regexp.MustCompile(`^[0-9a-z][0-9a-z-]*$`)
	// bandcampOwn are Bandcamp's own subdomains.
	bandcampOwn    = map[string]bool{"daily": true, "blog": true, "get": true, "help": true, "status": true, "api": true}
	youtubeHandle  = regexp.MustCompile(`^@[0-9A-Za-z._-]{3,30}$`)
	youtubeChannel = regexp.MustCompile(`^UC[0-9A-Za-z_-]{22}$`)
	youtubeName    = regexp.MustCompile(`^[0-9A-Za-z_-]+$`)
)

// profileHosts are the hosts that serve profiles. Another one of a platform can
// give a path another meaning: on.soundcloud.com/x is a short link, not user x.
var profileHosts = map[string]*regexp.Regexp{
	"spotify":    regexp.MustCompile(`^open\.spotify\.com$`),
	"bandcamp":   regexp.MustCompile(`^[^.]+\.bandcamp\.com$`),
	"instagram":  regexp.MustCompile(`^(www\.|m\.)?instagram\.com$`),
	"facebook":   regexp.MustCompile(`^((www|m|web|[a-z]{2}-[a-z]{2})\.)?facebook\.com$|^(www\.)?fb\.com$`),
	"twitter":    regexp.MustCompile(`^(www\.|m\.|mobile\.)?(twitter|x)\.com$`),
	"youtube":    regexp.MustCompile(`^(www\.|m\.)?youtube\.com$`),
	"soundcloud": regexp.MustCompile(`^(www\.|m\.)?soundcloud\.com$`),
}

// facebookIDs are the parts of a query that say which photo, post or page a
// Facebook address leads to. Without them it leads elsewhere.
var facebookIDs = []string{"id", "fbid", "story_fbid", "v", "set", "gid", "q"}

// platformPages are pages of a platform itself in the place of a name, besides
// those that mbtool.AccountOf knows.
var platformPages = map[string]bool{
	"about": true, "ads": true, "business": true, "charts": true, "compose": true, "dialog": true, "direct": true, "download": true,
	"gaming": true, "help": true, "hashtags": true, "jobs": true, "legal": true, "logout": true, "marketplace": true, "me": true, "media": true,
	"messages": true, "notes": true, "notifications": true, "photo": true, "photos": true, "plugins": true, "popular": true, "profile": true, "policies": true, "press": true, "privacy": true, "settings": true,
	"signin": true, "signup": true, "stations": true, "stream": true, "t": true, "tags": true, "terms": true, "topic": true, "tos": true, "upload": true, "video": true, "videos": true, "web": true,
}

const notAProfile = "not the address of a profile, in a form that this command reads"

// profile gives the plain address of the profile that a link leads to: https,
// without a query. A link to anything below a profile is refused.
func profile(field, raw string) (value, why string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", notAProfile
	}
	if u.User != nil {
		return "", "it carries a user name"
	}
	account, ok := mbtool.AccountOf(raw)
	if !ok || !profileHosts[field].MatchString(strings.ToLower(u.Hostname())) {
		return "", notAProfile
	}
	segments := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	last := ""
	if len(segments) > 0 {
		last = segments[len(segments)-1]
	}
	switch field {
	case "bandcamp":
		if bandcampName.MatchString(account.ID) && !bandcampOwn[account.ID] {
			return "https://" + account.ID + ".bandcamp.com", ""
		}
		return "", notAProfile
	case "spotify":
		// AccountOf has checked that the id follows "artist".
		if last != account.ID {
			return "", notAProfile
		}
	case "youtube":
		kind := strings.ToLower(segments[0])
		switch {
		case len(segments) == 1 && youtubeHandle.MatchString(last):
			return "https://www.youtube.com/" + last, ""
		case len(segments) == 2 && kind == "channel" && youtubeChannel.MatchString(last),
			len(segments) == 2 && (kind == "user" || kind == "c") && youtubeName.MatchString(last):
			return "https://www.youtube.com/" + kind + "/" + last, ""
		}
		return "", notAProfile
	default:
		if len(segments) != 1 {
			return "", notAProfile
		}
		last = strings.TrimPrefix(last, "@")
		if field == "facebook" && slices.ContainsFunc(facebookIDs, u.Query().Has) {
			return "", notAProfile
		}
		if platformPages[strings.ToLower(last)] || strings.Trim(last, "._-") == "" {
			return "", notAProfile
		}
	}
	if field == "instagram" {
		if value, err = utils.NormalizeInstagramHandle(last); err != nil || value == "" {
			return "", notAProfile
		}
		return value, ""
	}
	if n := names[field]; n.form.MatchString(last) && !strings.HasSuffix(strings.ToLower(last), ".php") {
		return n.base + last, ""
	}
	return "", notAProfile
}

// raws lists the links as MusicBrainz has them, each once.
func raws(links []theirLink) []string {
	var out []string
	for _, l := range links {
		if !slices.Contains(out, l.raw) {
			out = append(out, l.raw)
		}
	}
	return out
}
