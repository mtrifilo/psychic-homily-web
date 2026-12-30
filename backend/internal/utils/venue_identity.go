package utils

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
	"golang.org/x/text/unicode/norm"
)

// VenuePlace is where a venue is, as its row or a request states it.
type VenuePlace struct {
	City, State, Country string
}

// This file decides whether two venues are the same room: they are in the same
// place, and their names are the same once spelling, a leading "The" and the
// place written after the name are set aside. A similar name or an equal
// address is never enough, because the rooms of one building share both, and a
// wrong match puts shows in the wrong room while a missed one only leaves a
// twin to merge.
//
// The ph CLI applies the same rule (cli/src/lib/venueMatch.ts), so that its dry
// run says what this API will do. testdata/venue_match_corpus.json is read by
// the tests of both.

var venueWordBreaks = regexp.MustCompile(`[^\p{L}\p{N}\p{M}]+`)

// venueWords is s in lower case, without accents, as words of letters and
// digits. Only a mark on a Latin or Greek letter is an accent; on another
// letter it makes a different letter, and a mark on no letter is dropped.
func venueWords(s string) []string {
	var out strings.Builder
	keepMarks := false
	for _, r := range norm.NFD.String(s) {
		if unicode.IsMark(r) {
			if keepMarks {
				out.WriteRune(r)
			}
			continue
		}
		keepMarks = unicode.IsLetter(r) && !unicode.In(r, unicode.Latin, unicode.Greek)
		out.WriteRune(r)
	}
	s = strings.ToLower(norm.NFC.String(out.String()))
	s = strings.ReplaceAll(s, "&", " and ")
	s = venueNameApostrophes.ReplaceAllString(s, "")
	return strings.Fields(venueWordBreaks.ReplaceAllString(s, " "))
}

var placeAbbreviations = map[string]string{"st": "saint", "ft": "fort", "mt": "mount"}

func placeWords(s string) []string {
	return expandWords(venueWords(s), placeAbbreviations)
}

func expandWords(words []string, abbreviations map[string]string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = w
		if full, ok := abbreviations[w]; ok {
			out[i] = full
		}
	}
	return out
}

// VenueCityKey is a city's name reduced for comparison, so "St. Paul" and
// "Saint Paul" agree.
func VenueCityKey(city string) string {
	return strings.Join(placeWords(city), " ")
}

// venueRegion is one meaning of what a venue's place says about its region. The
// nations of the UK are one: stored rows name Glasgow in England.
type venueRegion struct {
	country, state string
	// other is a stated region that is neither a state nor a country: a
	// district, a province, or the city again.
	other string
}

// regionStates are the states, provinces and nations that venue rows name, by
// the code of their country.
var regionStates = map[string]map[string]string{
	"us": {
		"al": "alabama", "ak": "alaska", "az": "arizona", "ar": "arkansas", "ca": "california", "co": "colorado",
		"ct": "connecticut", "de": "delaware", "dc": "district of columbia", "fl": "florida", "ga": "georgia",
		"hi": "hawaii", "id": "idaho", "il": "illinois", "in": "indiana", "ia": "iowa", "ks": "kansas",
		"ky": "kentucky", "la": "louisiana", "me": "maine", "md": "maryland", "ma": "massachusetts",
		"mi": "michigan", "mn": "minnesota", "ms": "mississippi", "mo": "missouri", "mt": "montana",
		"ne": "nebraska", "nv": "nevada", "nh": "new hampshire", "nj": "new jersey", "nm": "new mexico",
		"ny": "new york", "nc": "north carolina", "nd": "north dakota", "oh": "ohio", "ok": "oklahoma",
		"or": "oregon", "pa": "pennsylvania", "pr": "puerto rico", "ri": "rhode island", "sc": "south carolina",
		"sd": "south dakota", "tn": "tennessee", "tx": "texas", "ut": "utah", "vt": "vermont", "va": "virginia",
		"wa": "washington", "wv": "west virginia", "wi": "wisconsin", "wy": "wyoming",
	},
	"ca": {
		"ab": "alberta", "bc": "british columbia", "mb": "manitoba", "nb": "new brunswick",
		"nl": "newfoundland labrador", "ns": "nova scotia", "nt": "northwest territories", "nu": "nunavut",
		"on": "ontario", "pe": "prince edward island", "qc": "quebec", "sk": "saskatchewan", "yt": "yukon",
	},
	"au": {
		"act": "australian capital territory", "nsw": "new south wales", "nt": "northern territory",
		"qld": "queensland", "sa": "south australia", "tas": "tasmania", "vic": "victoria", "wa": "western australia",
	},
	"gb": {"eng": "england", "sct": "scotland", "wls": "wales", "nir": "northern ireland"},
}

// countryAliases are country names in use that differ from the display names.
var countryAliases = map[string]string{
	"uk": "gb", "great britain": "gb", "usa": "us", "united states of america": "us", "the netherlands": "nl",
	"holland": "nl", "czech republic": "cz", "czechia": "cz", "turkey": "tr", "turkiye": "tr", "hong kong": "hk",
	"macau": "mo", "macao": "mo", "myanmar": "mm", "burma": "mm", "palestine": "ps", "ivory coast": "ci",
	"republic of ireland": "ie", "korea": "kr", "viet nam": "vn", "the bahamas": "bs", "bosnia": "ba", "macedonia": "mk", "north macedonia": "mk",
	"swaziland": "sz", "eswatini": "sz", "china mainland": "cn",
}

// countryCodes finds a country's code by its code, name or alias, and
// stateRegions the states a code or name can mean ("wa" is Washington and
// Western Australia).
var countryCodes, stateRegions = func() (map[string]string, map[string][]venueRegion) {
	countries, states := map[string]string{}, map[string][]venueRegion{}
	names := display.English.Regions()
	// A withdrawn code (FX, DD) has the name of the country that replaced it, so it is left out.
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			region, err := language.ParseRegion(string(a) + string(b))
			if err != nil || !region.IsCountry() || region.Canonicalize().String() != string(a)+string(b) {
				continue
			}
			code := strings.ToLower(region.String())
			countries[code] = code
			if name := regionName(names.Name(region)); name != "" {
				countries[name] = code
			}
		}
	}
	for alias, code := range countryAliases {
		countries[alias] = code
	}
	for country, byCode := range regionStates {
		for code, name := range byCode {
			region := venueRegion{country: country, state: name}
			if country == "gb" {
				region.state = ""
			}
			states[code] = append(states[code], region)
			states[name] = append(states[name], region)
		}
	}
	return countries, states
}()

// regionName is a region's name for lookup: folded like a venue's words, with
// the dots of "D.C." and the word "and" left out, and "d'Ivoire" as two words.
func regionName(s string) string {
	words := venueWords(strings.NewReplacer(".", "", "'", " ", "’", " ").Replace(s))
	return strings.Join(slices.DeleteFunc(words, func(w string) bool { return w == "and" }), " ")
}

// venueRegions are the meanings a place's region may have. A country field
// settles which one it is.
func venueRegions(p VenuePlace) []venueRegion {
	text, country := regionName(p.State), regionName(p.Country)
	regions := slices.Clone(stateRegions[text])
	if code, ok := countryCodes[text]; ok {
		regions = append(regions, venueRegion{country: code})
	}
	recognised := len(regions) > 0
	if !recognised {
		regions = []venueRegion{{}}
		if text != regionName(p.City) {
			regions[0].other = text
		}
	}
	code, ok := countryCodes[country]
	if !ok {
		if country == "" {
			return regions
		}
		if nations := stateRegions[country]; len(nations) > 0 {
			code = nations[0].country
		} else if recognised {
			return regions
		} else {
			// A country that is not recognised is still a different one from any
			// other, unless the state already settles it.
			code = country
		}
	}
	settled := slices.DeleteFunc(regions, func(r venueRegion) bool { return r.country != "" && r.country != code })
	if len(settled) == 0 {
		settled = []venueRegion{{}}
	}
	for i := range settled {
		settled[i].country = code
	}
	return settled
}

// fits reports whether two regions can be one. A state does not fit a place
// that states none: an empty state means a place that has none. Nor does a
// district fit a country it does not state, since which country it is in is not
// known.
func (a venueRegion) fits(b venueRegion) bool {
	if a.state != b.state {
		return false
	}
	if a.country != "" && b.country != "" && a.country != b.country {
		return false
	}
	if a.other != "" && b.other != "" {
		return a.other == b.other
	}
	return !(a.other != "" && a.country == "" && b.country != "") && !(b.other != "" && b.country == "" && a.country != "")
}

// SameVenueRegion reports whether two places can be in one state or country.
func SameVenueRegion(a, b VenuePlace) bool {
	theirs := venueRegions(b)
	return slices.ContainsFunc(venueRegions(a), func(r venueRegion) bool {
		return slices.ContainsFunc(theirs, r.fits)
	})
}

// stateSpellings are the ways a venue's name may write its state: as the row
// does, and as each code and name of it.
func stateSpellings(p VenuePlace) [][]string {
	text := regionName(p.State)
	if text == "" {
		return nil
	}
	spellings := [][]string{venueWords(p.State)}
	for _, byCode := range regionStates {
		for code, name := range byCode {
			if code == text || name == text {
				spellings = append(spellings, []string{code}, strings.Fields(name))
			}
		}
	}
	if code, ok := countryCodes[text]; ok {
		region := language.MustParseRegion(strings.ToUpper(code))
		spellings = append(spellings, strings.Fields(regionName(display.English.Regions().Name(region))))
	}
	return spellings
}

// SameVenuePlace reports whether two venues are in the same city. An unstated
// city is never the same as another.
func SameVenuePlace(a, b VenuePlace) bool {
	city := VenueCityKey(a.City)
	return city != "" && city == VenueCityKey(b.City) && SameVenueRegion(a, b)
}

// withoutTail returns name without tail at its end, and nil when it does not
// end so or has nothing else but an article.
func withoutTail(name, tail []string) []string {
	head := len(name) - len(tail)
	if len(tail) == 0 || head <= 0 || !slices.Equal(expandWords(name[head:], placeAbbreviations), tail) {
		return nil
	}
	if head == 1 && name[0] == "the" {
		return nil
	}
	return name[:head]
}

// VenueRoomWords are the words of a venue's name without its own city, or city
// and state, at the end.
func VenueRoomWords(name string, p VenuePlace) []string {
	words := venueWords(name)
	city := placeWords(p.City)
	if len(city) > 0 {
		for _, state := range append(stateSpellings(p), nil) {
			tail := slices.Concat(city, expandWords(state, placeAbbreviations))
			if head := withoutTail(words, tail); head != nil {
				words = head
				break
			}
		}
	}
	return words
}

// WithoutArticle is words without a leading "the", unless that is all there is.
func WithoutArticle(words []string) []string {
	if len(words) > 1 && words[0] == "the" {
		return words[1:]
	}
	return words
}

// VenueNameKey is what words are compared by. Spacing is left out of it, so
// "HiFi Annex" and "Hi-Fi Annex" agree. "St" is "Saint" at the start of a name
// (St. Vitus) and "Street" after it (7th St Entry).
func VenueNameKey(words []string) string {
	words = WithoutArticle(words)
	key := expandWords(words, venueNameAbbreviations)
	if len(words) > 0 && words[0] == "st" {
		key[0] = "saint"
	}
	return strings.Join(key, "")
}

// VenueSpellingKey is VenueNameKey of a text as written: a name with its city
// kept, or a street address.
func VenueSpellingKey(text string) string {
	return VenueNameKey(venueWords(text))
}

// VenueRoomKey is the name a venue is compared by: equal keys in the same place
// are the same room. A name of symbols only ("!!!") is compared as written.
func VenueRoomKey(name string, p VenuePlace) string {
	if key := VenueNameKey(VenueRoomWords(name, p)); key != "" {
		return key
	}
	return strings.ToLower(strings.TrimSpace(name))
}
