package fills

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"psychic-homily-backend/internal/utils"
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
	return utils.ValidateSocialHost(field, label, value)
}

// CheckPlace refuses a place with a name that is too long to store.
func CheckPlace(p Place) error {
	if utf8.RuneCountInString(p.City) > maxCityLength || utf8.RuneCountInString(p.State) > maxStateLength ||
		utf8.RuneCountInString(p.Country) > maxCountryLength {
		return errors.New("a name is too long to store")
	}
	return nil
}
