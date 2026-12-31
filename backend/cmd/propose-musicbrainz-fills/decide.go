package main

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/utils"
)

// decideAll gives one entry for each artist whose id names one MusicBrainz
// artist and stands on no other artist of ours, in the order given, and says why
// each other artist with an id is left out.
func decideAll(ours []*ourArtist, theirs *mbdump.Artists) ([]fills.Entry, []fills.LeftOut) {
	// An old id and the id that replaced it are one MusicBrainz artist.
	current := func(id string) string {
		if now, merged := theirs.MergedInto[id]; merged {
			return now
		}
		return id
	}
	holders := map[string][]*ourArtist{}
	for _, a := range ours {
		if a.MBID != "" {
			holders[current(a.MBID)] = append(holders[current(a.MBID)], a)
		}
	}
	entries, leftOut := []fills.Entry{}, []fills.LeftOut{}
	for _, a := range ours {
		if a.MBID == "" {
			continue
		}
		out := fills.LeftOut{ArtistID: a.ID, Name: a.Name, ID: a.MBID}
		now := current(a.MBID)
		their := theirs.ByID[a.MBID]
		switch {
		case len(holders[now]) > 1:
			out.Reason = fills.SharedID
			out.Also = describeArtists(holders[now], a.ID)
		case now != a.MBID:
			out.Reason, out.Also = fills.MergedID, "now "+now
		case their == nil:
			out.Reason = fills.UnknownID
		default:
			entries = append(entries, decide(a, their))
			continue
		}
		leftOut = append(leftOut, out)
	}
	withholdInUse(entries, ours)
	return entries, leftOut
}

func describeArtists(artists []*ourArtist, but uint) string {
	var out []string
	for _, a := range artists {
		if a.ID != but {
			out = append(out, fmt.Sprintf("artist %d, %s", a.ID, a.Name))
		}
	}
	return strings.Join(out, "; ")
}

func decide(a *ourArtist, their *mbdump.Artist) fills.Entry {
	e := fills.Entry{ArtistID: a.ID, Name: a.Name, Slug: a.Slug, NextShow: a.NextShow, OurPlace: a.Home.String(), Links: []fills.Link{}}
	e.MusicBrainz = fills.MusicBrainz{ID: their.MBID, Name: their.Name, NameDiffers: nameDiffers(a.Name, their.Name),
		Disambiguation: their.Disambiguation, Place: mbtool.DescribePlaces(their.Places)}
	byField := linksByField(their)
	compareLinks(&e, a.Links, their.URLs, byField)
	switch compareCountry(a.Home, their.Places) {
	case countryNotRead:
		e.NotCompared = append(e.NotCompared, fills.CountryContradiction)
	case countryDiffers:
		e.Contradictions = append(e.Contradictions, fills.Contradiction{Kind: fills.CountryContradiction,
			Text: fmt.Sprintf("our place is %s, MusicBrainz has %s", a.Home, e.MusicBrainz.Place)})
	}

	for _, column := range a.Links {
		if column.Value != "" {
			continue
		}
		if len(e.Contradictions) > 0 {
			e.Links = append(e.Links, fills.Link{Field: column.Field, Status: fills.Contradicted})
			continue
		}
		e.Links = append(e.Links, decideLink(column.Field, byField[column.Field]))
	}
	e.Place = decidePlace(a.Home, placeOf(their.Places))
	if len(e.Contradictions) > 0 && a.Home == (mbtool.Place{}) {
		e.Place = fills.Place{Status: fills.Contradicted}
	}
	return e
}

// nameDiffers compares names as the jobs do that saved ids by name. A name
// without a Latin letter or a digit has no such form, so it is compared as it is.
func nameDiffers(ours, theirs string) bool {
	a, b := pipeline.NormalizeArtistName(ours), pipeline.NormalizeArtistName(theirs)
	if a == "" && b == "" {
		return !strings.EqualFold(strings.TrimSpace(ours), strings.TrimSpace(theirs))
	}
	return a != b
}

// storedAccount reads one of our own links. Ours can be an album of a Bandcamp
// page, which names the page as well.
func storedAccount(link string) (mbtool.Account, bool) {
	account, ok := mbtool.AccountOf(link)
	if !ok {
		if u, err := url.Parse(strings.TrimSpace(link)); err == nil && utils.IsBandcampArtistHost(strings.ToLower(u.Hostname())) {
			return mbtool.AccountOf("https://" + u.Hostname())
		}
	}
	return account, ok
}

// compareLinks notes in e which of our links MusicBrainz has, ended or not, and
// which are on a platform where it has current profiles but none of ours. An
// album of ours on a label's Bandcamp page counts as such, since nothing shows
// whose page it is.
func compareLinks(e *fills.Entry, ours []mbtool.LinkColumn, theirs []mbdump.ArtistURL, byField map[string][]theirLink) {
	e.Contradictions, e.Agrees, e.NotCompared = []fills.Contradiction{}, []string{}, []string{}
	known := map[mbtool.Account]bool{}
	for _, link := range theirs {
		if account, ok := mbtool.AccountOf(link.URL); ok {
			known[account] = true
		}
	}
	current := map[string][]string{}
	for _, field := range platformFields {
		for _, l := range byField[field] {
			if account, ok := mbtool.AccountOf(l.value); ok && !l.ended {
				current[account.Platform] = append(current[account.Platform], l.raw)
			}
		}
	}
	// Two of our fields can hold accounts on one platform, such as an older page
	// as the website.
	confirmed := map[string]bool{}
	for _, column := range ours {
		if account, ok := storedAccount(column.URL); ok && known[account] {
			e.Agrees = append(e.Agrees, column.Field)
			confirmed[account.Platform] = true
		}
	}
	for _, column := range ours {
		account, ok := storedAccount(column.URL)
		switch {
		case !ok:
			if column.Value != "" && len(byField[column.Field]) > 0 {
				e.NotCompared = append(e.NotCompared, column.Field)
			}
		case !confirmed[account.Platform] && len(current[account.Platform]) > 0:
			e.Contradictions = append(e.Contradictions, fills.Contradiction{Kind: column.Field,
				Text: fmt.Sprintf("we have %s, MusicBrainz has %s", column.URL, strings.Join(current[account.Platform], " and "))})
		}
	}
}

// decideLink chooses among the links that MusicBrainz has for an empty column.
// The artist links job took the first in the order of the live service. The
// download does not hold that order, so several give no proposal here.
// A link that cannot be read may be another profile, so it counts as one of them.
func decideLink(field string, theirs []theirLink) fills.Link {
	endedAccounts := map[mbtool.Account]bool{}
	for _, l := range theirs {
		if account, ok := mbtool.AccountOf(l.raw); ok && l.ended {
			endedAccounts[account] = true
		}
	}
	var fits, unusable, ended, otherKind []theirLink
	accounts := map[mbtool.Account]bool{}
	for _, l := range theirs {
		account, _ := mbtool.AccountOf(l.value)
		switch {
		// One page can be linked twice. If either says that it ended, it may have.
		case l.ended, l.value != "" && endedAccounts[account]:
			ended = append(ended, l)
		case l.otherKind:
			otherKind = append(otherKind, l)
		case l.value == "":
			unusable = append(unusable, l)
		default:
			accounts[account] = true
			fits = append(fits, l)
		}
	}
	// A page below the profile that fits, such as one track, is no other profile.
	unusable = slices.DeleteFunc(unusable, func(l theirLink) bool {
		account, ok := mbtool.AccountOf(l.raw)
		return ok && accounts[account]
	})
	result := func(status fills.Status, why string, found []theirLink) fills.Link {
		return fills.Link{Field: field, Status: status, Why: why, Found: raws(found)}
	}
	switch {
	case len(accounts) > 1:
		return result(fills.Several, "", slices.Concat(fits, unusable))
	case len(accounts) == 1 && len(unusable) > 0:
		return result(fills.Several, "one fits, and of another: "+unusable[0].why, slices.Concat(fits, unusable))
	case len(accounts) == 1:
		out := result(fills.Proposed, "", fits)
		out.Value = slices.MinFunc(fits, preferred).value
		return out
	case len(unusable) > 0:
		return result(fills.Invalid, unusable[0].why, unusable)
	case len(ended) > 0:
		return result(fills.EndedOnly, "", ended)
	case len(otherKind) > 0:
		return result(fills.OtherKind, otherKind[0].why, otherKind)
	}
	return result(fills.None, "", nil)
}

// preferred orders the spellings of one page: https before http, then the
// shortest, so that the order of the export does not decide.
func preferred(a, b theirLink) int {
	http := func(l theirLink) int {
		if strings.HasPrefix(l.value, "http://") {
			return 1
		}
		return 0
	}
	return cmp.Or(http(a)-http(b), len(a.value)-len(b.value), strings.Compare(a.value, b.value))
}

// withholdInUse takes back each proposed link that another artist of ours has,
// or that is proposed for another as well: one of the two would be wrong, or the
// link is one of a group.
func withholdInUse(entries []fills.Entry, ours []*ourArtist) {
	stored, proposed := map[mbtool.Account][]uint{}, map[mbtool.Account][]uint{}
	for _, a := range ours {
		for _, column := range a.Links {
			if account, ok := storedAccount(column.URL); ok && !slices.Contains(stored[account], a.ID) {
				stored[account] = append(stored[account], a.ID)
			}
		}
	}
	for _, e := range entries {
		for _, l := range e.Links {
			if account, ok := mbtool.AccountOf(l.Value); ok {
				proposed[account] = append(proposed[account], e.ArtistID)
			}
		}
	}
	for _, e := range entries {
		others := func(users []uint) string {
			var out []string
			for _, artist := range users {
				if artist != e.ArtistID {
					out = append(out, fmt.Sprint(artist))
				}
			}
			return strings.Join(out, ", ")
		}
		for i := range e.Links {
			l := &e.Links[i]
			account, ok := mbtool.AccountOf(l.Value)
			if !ok {
				continue
			}
			if artists := others(stored[account]); artists != "" {
				l.Status, l.Value, l.Why = fills.InUse, "", "it is the stored link of our artist "+artists
			} else if artists := others(proposed[account]); artists != "" {
				l.Status, l.Value, l.Why = fills.InUse, "", "it would also be proposed for our artist "+artists
			}
		}
	}
}
