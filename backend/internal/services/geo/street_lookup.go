package geo

import (
	"context"
	"strings"
)

// StreetLookupRulesVersion names the rules an address lookup runs under:
// StreetLookupLadder, NormalizeStreetForLookup, ExpandStreetAbbreviations, and
// what GeocodeAddressVerified sends and accepts (verifyAddressRow,
// searchRowLimit). Callers that memoize a miss store it with the miss, so a
// miss recorded under other rules is retried once. Bump it with any change to
// those that could resolve an address that used to miss; otherwise the venues
// already memoized as misses never get the change.
const StreetLookupRulesVersion = "v2"

// StreetLookup is one rung of StreetLookupLadder: the street to send and
// whether it goes through the verified fallback. LinePostcode applies only to
// a verified rung.
type StreetLookup struct {
	Street       string
	Verified     bool
	LinePostcode string
}

// Run sends this rung's lookup: q with its street replaced by l.Street.
// AddressQuery is a value type, so the scoping fields stay intact and a common
// street name still resolves in the right place.
func (l StreetLookup) Run(ctx context.Context, ag AddressGeocoder, q AddressQuery) (AddressResult, bool, error) {
	q.Street = l.Street
	if l.Verified {
		q.LinePostcode = l.LinePostcode
		return ag.GeocodeAddressVerified(ctx, q)
	}
	return ag.GeocodeAddress(ctx, q)
}

// StreetLookupLadder lists the lookups for one address, to be tried in order
// until one hits, at most three:
//
//  1. the street EXACTLY AS STORED (rawStreet; q.Street when empty);
//  2. q.Street, the abbreviation-expanded street, when it differs;
//  3. the street normalised for lookup (NormalizeStreetForLookup), when it
//     differs from both. It runs only when the address is verifiable.
//
// No form is sent twice.
//
// An address is verifiable when its normalised street has a leading house
// number and its state and country resolve to a country (CanVerifyAddress).
// Every rung of a verifiable address goes through GeocodeAddressVerified, the
// stored form included: the structured search's first row is not trusted
// as is, since it has placed venues in another town ("868 Fourth Avenue",
// San Diego, on East 4th Avenue in Escondido) and on a road point a
// kilometre off. An address that is not verifiable (a number-last line, a
// country that does not resolve) keeps the stored and expanded rungs as plain
// GeocodeAddress lookups that take the first row, and gets no rewrite: there
// is nothing to check a rewritten hit against.
//
// The order is the whole design, and it is deliberately the opposite of the
// obvious one. Rewriting first looks right, since the rewrite is the fix, but
// it can DEGRADE a venue that works today: for an address like
// "3800 MLK Jr Blvd", the expanded "Martin Luther King" form may well resolve,
// yet resolve to the multi-mile named road rather than the address node. That
// is still a hit, so no later rung runs, and the write replaces correct
// rooftop coordinates with a worse interpolated point. Stored-first means a
// rewrite only ever runs where the stored form had no acceptable answer.
func StreetLookupLadder(q AddressQuery, rawStreet string) []StreetLookup {
	expanded := strings.TrimSpace(q.Street)
	raw := strings.TrimSpace(rawStreet)
	if raw == "" {
		raw = expanded
	}
	verified := CanVerifyAddress(q)
	postcode := ""
	if verified {
		postcode = StreetLinePostcode(raw, q.City)
	}
	rung := func(street string) StreetLookup {
		return StreetLookup{Street: street, Verified: verified, LinePostcode: postcode}
	}
	ladder := []StreetLookup{rung(raw)}
	if expanded != raw {
		ladder = append(ladder, rung(expanded))
	}
	normalized := NormalizeStreetForLookup(expanded, q.City)
	if !verified || normalized == raw || normalized == expanded {
		return ladder
	}
	return append(ladder, rung(normalized))
}

// CanVerifyAddress reports whether a row can be checked against q
// (verifyAddressRow): its normalised street starts with a house number, and
// its state and country resolve to a country.
func CanVerifyAddress(q AddressQuery) bool {
	return StreetHouseNumber(NormalizeStreetForLookup(q.Street, q.City)) != "" &&
		ResolveCountryISO(q.State, q.Country) != ""
}
