package geo

import (
	"context"
	"strings"
)

// StreetLookupRulesVersion names the rules an address lookup runs under:
// StreetLookupLadder, NormalizeStreetForLookup, ExpandStreetAbbreviations, and
// what GeocodeAddress sends and accepts (acceptAddressRows, searchRowLimit).
// Callers that memoize a miss store it with the miss, so a miss recorded under
// other rules is retried once. Bump it with any change to those that could
// resolve an address that used to miss; otherwise the venues already memoized
// as misses never get the change.
const StreetLookupRulesVersion = "v2"

// StreetLookup is one rung of StreetLookupLadder: the street to send, and the
// postcode found in the stored line's tail, which the rewritten street no
// longer carries but acceptAddressRows still checks against.
type StreetLookup struct {
	Street       string
	LinePostcode string
}

// Run sends this rung's lookup: q with its street replaced by l.Street.
// AddressQuery is a value type, so the scoping fields stay intact and a common
// street name still resolves in the right place.
func (l StreetLookup) Run(ctx context.Context, ag AddressGeocoder, q AddressQuery) (AddressResult, bool, error) {
	q.Street = l.Street
	q.LinePostcode = l.LinePostcode
	return ag.GeocodeAddress(ctx, q)
}

// StreetLookupLadder lists the lookups for one address, to be tried in order
// until one hits, at most three:
//
//  1. the street EXACTLY AS STORED (rawStreet; q.Street when empty);
//  2. q.Street, the abbreviation-expanded street, when it differs;
//  3. the street normalised for lookup (NormalizeStreetForLookup), when it
//     differs from both and the address can be rewritten: its normalised
//     street starts with a house number and its state and country resolve to
//     a country. Anything else has no house number for acceptAddressRows to
//     hold a rewritten street to.
//
// No form is sent twice, and every rung is accepted through the same guards
// (acceptAddressRows); the ladder only decides what to send.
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
	postcode := StreetLinePostcode(raw, q.City)
	ladder := []StreetLookup{{Street: raw, LinePostcode: postcode}}
	if expanded != raw {
		ladder = append(ladder, StreetLookup{Street: expanded, LinePostcode: postcode})
	}
	normalized := NormalizeStreetForLookup(expanded, q.City)
	if normalized == raw || normalized == expanded ||
		StreetHouseNumber(normalized) == "" || ResolveCountryISO(q.State, q.Country) == "" {
		return ladder
	}
	return append(ladder, StreetLookup{Street: normalized, LinePostcode: postcode})
}
