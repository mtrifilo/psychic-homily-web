package fills

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/utils"
	"psychic-homily-backend/internal/utils/urlguard"
)

// The caps of the API that edits an artist, no wider than the columns.
const (
	maxLinkLength    = 255
	maxCityLength    = 100
	maxStateLength   = 10
	maxCountryLength = 100
)

// CheckLink applies the checks of the paths that write an artist's links.
func CheckLink(field, value string) error {
	label, ok := utils.SocialFieldLabels[field]
	if !ok {
		return fmt.Errorf("%q is no link field", field)
	}
	if n := utf8.RuneCountInString(value); n > maxLinkLength {
		return fmt.Errorf("%s has %d characters, more than %d", label, n, maxLinkLength)
	}
	if err := utils.ValidateHTTPURL(value, label); err != nil {
		return err
	}
	if err := utils.ValidateSocialHost(field, label, value); err != nil {
		return err
	}
	return checkPublicName(label, value)
}

var asciiHost = regexp.MustCompile(`^[0-9A-Za-z.-]+$`)

// checkPublicName refuses an address whose host is not a public name. Anybody
// can edit MusicBrainz, and a stored address is opened by our visitors: one
// could lead into their own network. A host outside ASCII is read differently by
// Go and by a browser; MusicBrainz writes such names in their ASCII form.
func checkPublicName(label, value string) error {
	u, err := url.Parse(value)
	if err != nil || !asciiHost.MatchString(u.Hostname()) || !strings.Contains(strings.Trim(u.Hostname(), "."), ".") {
		return fmt.Errorf("%s has a host that is no public name", label)
	}
	if u.Port() != "" || urlguard.ParseHostIP(u.Hostname()) != nil {
		return fmt.Errorf("%s names a port or a numeric address", label)
	}
	_, err = urlguard.CheckLiteralHost(value, label)
	return err
}

// CheckPageLink is CheckLink for a link that is about to be stored: it must also
// lead to a page by itself, and in a platform's column to somebody's profile.
func CheckPageLink(field, value string) error {
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("the %s link has space around it", field)
	}
	if strings.ContainsAny(value, "?#") {
		return fmt.Errorf("the %s link has a query or a fragment", field)
	}
	if err := CheckLink(field, value); err != nil {
		return err
	}
	if account, ok := PageAccount(value); !ok || field != Website && account.Platform == "" {
		return fmt.Errorf("%q is the page of nobody", value)
	}
	return nil
}

// CheckPlace refuses a place with a name that is too long to store.
func CheckPlace(p Place) error {
	if utf8.RuneCountInString(p.City) > maxCityLength || utf8.RuneCountInString(p.State) > maxStateLength ||
		utf8.RuneCountInString(p.Country) > maxCountryLength {
		return errors.New("a name is too long to store")
	}
	return nil
}

// CheckPlacePart is CheckPlace for one of city, state and country that a person
// wrote: a US state has to be given as its code and a country by the name we
// store.
func CheckPlacePart(column, value string) error {
	switch column {
	case "city":
		return CheckPlace(Place{City: value})
	case "state":
		if code, isName := utils.StateNameToAbbrev(value); isName && code != value {
			return fmt.Errorf("we store the state %q as %s", value, code)
		}
		return CheckPlace(Place{State: value})
	case "country":
		iso, _ := geo.CountryToISO(value)
		if name, known := geo.CanonicalCountryName(iso); !known {
			return fmt.Errorf("our list of countries does not have %q", value)
		} else if name != value {
			return fmt.Errorf("we store the country %q as %q", value, name)
		}
		return CheckPlace(Place{Country: value})
	}
	return fmt.Errorf("%q is no part of a place", column)
}
