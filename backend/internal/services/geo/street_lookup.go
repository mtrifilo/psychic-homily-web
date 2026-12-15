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
// whether it goes through the verified fallback. Form and LinePostcode apply
// only to a verified rung.
type StreetLookup struct {
	Street       string
	Verified     bool
	Form         LookupForm
	LinePostcode string
}

// Run sends this rung's lookup: q with its street replaced by l.Street.
// AddressQuery is a value type, so the scoping fields stay intact and a common
// street name still resolves in the right place.
func (l StreetLookup) Run(ctx context.Context, ag AddressGeocoder, q AddressQuery) (AddressResult, bool, error) {
	q.Street = l.Street
	if l.Verified {
		q.LinePostcode = l.LinePostcode
		return ag.GeocodeAddressVerified(ctx, q, l.Form)
	}
	return ag.GeocodeAddress(ctx, q)
}

// StreetLookupLadder lists the lookups for one address, to be tried in order
// until one hits:
//
//  1. the street EXACTLY AS STORED (rawStreet; q.Street when empty);
//  2. q.Street, the abbreviation-expanded street, when it differs;
//  3. the street normalised for lookup (NormalizeStreetForLookup), verified,
//     as a structured search, when it differs from both;
//  4. the normalised street, verified, as one free-text line.
//
// Rungs 3 and 4 need a leading house number to verify a row against; a street
// without one gets rungs 1 and 2 only. No form is sent twice.
//
// The order is the whole design, and it is deliberately the opposite of the
// obvious one. Rewriting first looks right, since the rewrite is the fix, but
// it can DEGRADE a venue that works today: for an address like
// "3800 MLK Jr Blvd", the expanded "Martin Luther King" form may well resolve,
// yet resolve to the multi-mile named road rather than the address node. That
// is still a hit, so no later rung runs, and the write replaces correct
// rooftop coordinates with a worse interpolated point. Stored-first
// guarantees that anything resolving today resolves to the identical point
// tomorrow, and every rewrite only ever runs where there was no answer at all.
func StreetLookupLadder(q AddressQuery, rawStreet string) []StreetLookup {
	expanded := strings.TrimSpace(q.Street)
	raw := strings.TrimSpace(rawStreet)
	if raw == "" {
		raw = expanded
	}
	ladder := []StreetLookup{{Street: raw}}
	if expanded != raw {
		ladder = append(ladder, StreetLookup{Street: expanded})
	}
	normalized := NormalizeStreetForLookup(expanded, q.City)
	if StreetHouseNumber(normalized) == "" {
		return ladder
	}
	postcode := StreetLinePostcode(raw, q.City)
	if normalized != raw && normalized != expanded {
		ladder = append(ladder, StreetLookup{Street: normalized, Verified: true, Form: LookupStructured, LinePostcode: postcode})
	}
	return append(ladder, StreetLookup{Street: normalized, Verified: true, Form: LookupFreeText, LinePostcode: postcode})
}
