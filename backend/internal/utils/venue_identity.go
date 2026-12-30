package utils

import (
	"regexp"
	"slices"
	"strings"
	"sync"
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
// The ph CLI has the same SameRoom (cli/src/lib/venueMatch.ts), and
// testdata/venue_match_corpus.json is read by the tests of both. What each does
// with an exact name in a region that cannot be compared differs: this API takes
// the stored venue, the CLI asks for the place as stored.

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
	s = strings.NewReplacer("&", " and ", "ς", "σ").Replace(s)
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
	"gb": {"eng": "england", "sct": "scotland", "wls": "wales", "nir": "northern ireland", "ni": "northern ireland"},
}

// provinceCodes are region codes that people write as a state, for the countries
// most venues abroad are in. Many are also the code of a country: "BE" is Berlin
// and Belgium. A code of a country that is not here is read as that other
// country, and so is one that is also a state: see cityProvinces.
var provinceCodes = map[string][]string{
	"de": strings.Fields("bb be bw by hb he hh mv ni nw rp sh sl sn st th"),
	"it": strings.Fields("ag al an ao ap aq ar at av ba bg bi bl bn bo br bs bt bz ca cb ce ch cl cn co cr cs ct cz en " +
		"fc fe fg fi fm fr ge go gr im is kr lc le li lo lt lu mb mc me mi mn mo ms mt na no nu or pa pc pd pe pg " +
		"pi pn po pr pt pu pv pz ra rc re rg ri rm rn ro sa si so sp sr ss su sv ta te tn to tp tr ts tv ud va vb " +
		"vc ve vi vr vt vv"),
	"mx": strings.Fields("ag bc bs ch cl cm co cs df dg gr gt hg ja mi mo mx na nl oa pu qr qt si sl so tb tl tm ve yu za"),
	"nl": strings.Fields("dr fl fr ge gr li nb nh ov ut ze zh"),
	"ch": strings.Fields("ag ai ar be bl bs fr ge gl gr ju lu ne nw ow sg sh so sz tg ti ur vd vs zg zh"),
	"es": strings.Fields("an ar as cn cb cl cm ct ex ga ib ri md mc nc pv vc"),
}

// cityProvinces has the cities whose province code is also the code of a state.
// Only the city itself is meant by it: "CA" is Cagliari, but Venice, CA is in
// California.
var cityProvinces = map[string]venueRegion{
	"milan": {country: "it", state: "mi"}, "milano": {country: "it", state: "mi"}, "palermo": {country: "it", state: "pa"},
	"modena": {country: "it", state: "mo"}, "tijuana": {country: "mx", state: "bc"}, "mexicali": {country: "mx", state: "bc"},
	"monterrey": {country: "mx", state: "nl"}, "barcelona": {country: "es", state: "ct"}, "madrid": {country: "es", state: "md"},
	"amsterdam": {country: "nl", state: "nh"}, "haarlem": {country: "nl", state: "nh"},
}

// countryAliases are country names in use that differ from the display names.
var countryAliases = map[string]string{
	"uk": "gb", "great britain": "gb", "usa": "us", "united states of america": "us", "the netherlands": "nl",
	"holland": "nl", "czech republic": "cz", "czechia": "cz", "turkey": "tr", "turkiye": "tr", "hong kong": "hk",
	"macau": "mo", "macao": "mo", "myanmar": "mm", "burma": "mm", "palestine": "ps", "ivory coast": "ci",
	"republic of ireland": "ie", "korea": "kr", "viet nam": "vn", "the bahamas": "bs", "bosnia": "ba", "macedonia": "mk", "north macedonia": "mk",
	"swaziland": "sz", "eswatini": "sz", "china mainland": "cn",
}

// regionTables finds a region by its code, name or alias.
type regionTables struct {
	countries map[string]string
	// states has every state a text can mean ("wa" is Washington and Western
	// Australia).
	states map[string][]venueRegion
	// spellings has the other ways to write a region, for the end of a name.
	spellings map[string][][]string
}

var regionLookup = sync.OnceValue(func() regionTables {
	t := regionTables{map[string]string{}, map[string][]venueRegion{}, map[string][][]string{}}
	names := display.English.Regions()
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			// A withdrawn code (FX, DD) has the name of the country that replaced
			// it, so it is left out.
			region, err := language.ParseRegion(string(a) + string(b))
			if err != nil || !region.IsCountry() || region.Canonicalize().String() != string(a)+string(b) {
				continue
			}
			code, name := strings.ToLower(region.String()), regionName(names.Name(region))
			t.countries[code] = code
			if name != "" {
				t.countries[name] = code
				t.spellings[code] = append(t.spellings[code], strings.Fields(name))
			}
		}
	}
	for alias, code := range countryAliases {
		t.countries[alias] = code
		t.spellings[alias] = append(t.spellings[alias], t.spellings[code]...)
	}
	// In a fixed order: a country field of "WA" is read as the first.
	for _, country := range []string{"us", "ca", "au", "gb"} {
		for code, name := range regionStates[country] {
			region := venueRegion{country: country, state: name}
			if country == "gb" {
				region.state = ""
			}
			for _, text := range []string{code, name} {
				t.states[text] = append(t.states[text], region)
				t.spellings[text] = append(t.spellings[text], []string{code}, strings.Fields(name))
			}
		}
	}
	return t
})

// regionName is a region's name for lookup: folded like a venue's words, with
// the dots of "D.C." and the word "and" left out, and "d'Ivoire" as two words.
func regionName(s string) string {
	words := venueWords(strings.NewReplacer(".", "", "'", " ", "’", " ").Replace(s))
	return strings.Join(slices.DeleteFunc(words, func(w string) bool { return w == "and" }), " ")
}

// venueRegions are the meanings a place's region may have. A country field
// settles which one it is.
func venueRegions(p VenuePlace) []venueRegion {
	lookup := regionLookup()
	text, country := regionName(p.State), regionName(p.Country)
	regions := slices.Clone(lookup.states[text])
	if code, ok := lookup.countries[text]; ok {
		regions = append(regions, venueRegion{country: code})
	}
	recognised := len(regions) > 0
	if !recognised {
		regions = []venueRegion{{}}
		if text != regionName(p.City) {
			regions[0].other = text
		}
	}
	code, ok := lookup.countries[country]
	if !ok {
		if country == "" {
			return regions
		}
		if nations := lookup.states[country]; len(nations) > 0 {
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
	return !a.isDistrictBeside(b) && !b.isDistrictBeside(a)
}

// isDistrictBeside reports a district of no stated country beside a place that
// states its country.
func (a venueRegion) isDistrictBeside(b venueRegion) bool {
	return a.other != "" && a.country == "" && b.country != ""
}

// stateSpellings are the ways a venue's name may write its state: as the row
// does, and as each code and name of it.
func stateSpellings(p VenuePlace) [][]string {
	text := regionName(p.State)
	if text == "" {
		return nil
	}
	return append([][]string{venueWords(p.State)}, regionLookup().spellings[text]...)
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

// roomWords are the words of a venue's name without its own city, or city and
// state, at the end.
func roomWords(name string, p VenuePlace) []string {
	words, city := venueWords(name), placeWords(p.City)
	if len(city) == 0 {
		return words
	}
	for _, state := range append(stateSpellings(p), nil) {
		if head := withoutTail(words, slices.Concat(city, expandWords(state, placeAbbreviations))); head != nil {
			return head
		}
	}
	return words
}

// withoutArticle is words without a leading "the", unless that is all there is.
func withoutArticle(words []string) []string {
	if len(words) > 1 && words[0] == "the" {
		return words[1:]
	}
	return words
}

// nameKey is what words are compared by. Spacing is left out of it, so
// "HiFi Annex" and "Hi-Fi Annex" agree. "St" is "Saint" at the start of a name
// (St. Vitus) and "Street" after it (7th St Entry).
func nameKey(words []string) string {
	words = withoutArticle(words)
	key := expandWords(words, venueNameAbbreviations)
	if len(words) > 0 && words[0] == "st" {
		key[0] = "saint"
	}
	return strings.Join(key, "")
}

// VenueAddressKey is what a street address is compared by.
func VenueAddressKey(address string) string {
	return nameKey(venueWords(address))
}

// VenueIdentity is what a venue is compared by, worked out once.
type VenueIdentity struct {
	city     string
	state    string
	country  string
	regions  []venueRegion
	words    []string
	key      string
	spelling string
}

// IdentifyVenue reduces a venue to what it is compared by.
func IdentifyVenue(name string, p VenuePlace) VenueIdentity {
	v := VenueIdentity{
		city:     VenueCityKey(p.City),
		state:    regionName(p.State),
		country:  regionName(p.Country),
		regions:  venueRegions(p),
		words:    expandWords(withoutArticle(roomWords(name, p)), venueNameAbbreviations),
		spelling: nameKey(venueWords(name)),
	}
	v.key = nameKey(roomWords(name, p))
	if v.key == "" {
		// A name of symbols only ("!!!") is compared as written.
		v.key = strings.ToLower(strings.TrimSpace(name))
	}
	return v
}

// SameRoom is the rule of this file: the same place and the same name.
func (v VenueIdentity) SameRoom(o VenueIdentity) bool {
	return v.SameName(o) && v.SamePlace(o)
}

// SameName compares the names without the city at their end.
func (v VenueIdentity) SameName(o VenueIdentity) bool {
	return v.key != "" && v.key == o.key
}

// SameSpelling compares the names with everything that follows them.
func (v VenueIdentity) SameSpelling(o VenueIdentity) bool {
	return v.spelling == o.spelling
}

// SamePlace reports whether two venues are in the same city. An unstated city is
// never the same as another.
func (v VenueIdentity) SamePlace(o VenueIdentity) bool {
	return v.SameCity(o) && v.SameRegion(o)
}

// SameRegion reports whether two venues can be in one state or country.
func (v VenueIdentity) SameRegion(o VenueIdentity) bool {
	// One text means one region, even when only one side states the country that
	// settles it: "MI" is Milan's province beside Italy and Michigan alone.
	if v.state != "" && v.state == o.state && (v.country == "" || o.country == "") {
		return true
	}
	// "GA" is Georgia and Gabon. Beside a place that states no region only the
	// state is meant, and a state does not fit there.
	if v.unplaced() && o.mayBeState() || o.unplaced() && v.mayBeState() {
		return false
	}
	return anyPair(v.regions, o.regions, venueRegion.fits)
}

func (v VenueIdentity) unplaced() bool { return v.state == "" && v.country == "" }

func (v VenueIdentity) mayBeState() bool {
	return slices.ContainsFunc(v.regions, func(r venueRegion) bool { return r.state != "" })
}

// SameCity compares the names of the cities alone.
func (v VenueIdentity) SameCity(o VenueIdentity) bool {
	return v.city != "" && v.city == o.city
}

// InAnotherRegion reports whether two venues are known to be in different states
// or countries. It is narrower than !SameRegion: a region that is not stated or
// not recognised ("Mass.") is not known to be another one, and nor is a province
// code of the other's country ("BE" beside Germany).
func (v VenueIdentity) InAnotherRegion(o VenueIdentity) bool {
	if v.mayBeProvinceOf(o) || o.mayBeProvinceOf(v) {
		return false
	}
	return !anyPair(v.regions, o.regions, func(a, b venueRegion) bool {
		sameState := a.state == "" || b.state == "" || a.state == b.state
		sameCountry := a.country == "" || b.country == "" || a.country == b.country
		return sameState && sameCountry
	})
}

func (v VenueIdentity) mayBeProvinceOf(o VenueIdentity) bool {
	return v.country == "" && slices.ContainsFunc(o.regions, func(r venueRegion) bool {
		if v.mayBeState() {
			return r.country != "" && cityProvinces[v.city] == venueRegion{country: r.country, state: v.state}
		}
		return slices.Contains(provinceCodes[r.country], v.state)
	})
}

func anyPair(a, b []venueRegion, match func(a, b venueRegion) bool) bool {
	return slices.ContainsFunc(a, func(x venueRegion) bool {
		return slices.ContainsFunc(b, func(y venueRegion) bool { return match(x, y) })
	})
}

// SimilarName reports whether every word of one name is in the other: a hall
// and its lawn, a club and its back room.
func (v VenueIdentity) SimilarName(o VenueIdentity) bool {
	short, long := v.words, o.words
	if len(short) > len(long) {
		short, long = long, short
	}
	return len(short) > 0 && !slices.ContainsFunc(short, func(w string) bool { return !slices.Contains(long, w) })
}
