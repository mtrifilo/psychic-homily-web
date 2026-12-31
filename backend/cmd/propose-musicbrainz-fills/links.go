package main

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"psychic-homily-backend/internal/services/enrich"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

const website = "website"

// platformFields are the link columns that hold a page on one platform.
var platformFields = []string{"spotify", "bandcamp", "instagram", "facebook", "twitter", "youtube", "soundcloud"}

// maxLinkLength is the width of an artist's link columns, and the cap of the API.
const maxLinkLength = 255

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
	raw   string
	ended bool
	// value is what the column would hold, or empty with the reason in why.
	value, why string
}

// linksByField sorts a MusicBrainz artist's links into our columns. Links that
// no column is for are left out.
func linksByField(theirs *mbdump.Artist) map[string][]theirLink {
	byField := map[string][]theirLink{}
	for _, link := range theirs.URLs {
		field := fieldOf(link)
		if field == "" {
			continue
		}
		l := theirLink{raw: link.URL, ended: link.Ended}
		if field == website {
			l.value, l.why = homepage(link)
		} else {
			l.value, l.why = profile(field, link.URL)
		}
		if l.value != "" {
			if err := validate(field, l.value); err != nil {
				l.value, l.why = "", err.Error()
			}
		}
		byField[field] = append(byField[field], l)
	}
	return byField
}

// fieldOf names the column a link belongs in, or "" for none.
func fieldOf(link mbdump.ArtistURL) string {
	u, err := url.Parse(strings.TrimSpace(link.URL))
	if err == nil && u.Hostname() != "" {
		// YouTube Music makes a channel for every artist by itself.
		if strings.EqualFold(u.Hostname(), "music.youtube.com") {
			return ""
		}
		host := (&url.URL{Scheme: "https", Host: u.Host}).String()
		for _, field := range platformFields {
			if utils.ValidateSocialHost(field, field, host) == nil {
				if ownPage[link.Relation] {
					return field
				}
				return ""
			}
		}
	}
	if link.Relation == officialHomepage {
		return website
	}
	return ""
}

// homepage reads an official homepage as the artist links job does, with two
// differences. That job drops a query, which can lead to another page, so an
// address with one is refused here. It also turns http into https, which a site
// may not answer, so the address keeps the scheme that MusicBrainz has.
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
	if !ok {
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

// validate applies the checks of the paths that write an artist's links.
func validate(field, value string) error {
	label := utils.SocialFieldLabels[field]
	if n := utf8.RuneCountInString(value); n > maxLinkLength {
		return fmt.Errorf("%s has %d characters, more than %d", label, n, maxLinkLength)
	}
	if err := utils.ValidateHTTPURL(value, label); err != nil {
		return err
	}
	return utils.ValidateSocialHost(field, label, value)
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
