package main

import (
	"fmt"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/pipeline"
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
	e := fills.Entry{ArtistID: a.ID, Name: a.Name, Slug: a.Slug, NextShow: a.NextShow, Links: []fills.Link{}}
	e.MusicBrainz = fills.MusicBrainz{ID: their.MBID, Name: their.Name, NameDiffers: nameDiffers(a.Name, their.Name),
		Disambiguation: their.Disambiguation, Place: mbtool.DescribePlaces(their.Places)}
	e.Contradictions, e.Agrees = compareLinks(a.Links, their.URLs)
	if countryContradicts(a.Home, their.Places) {
		e.Contradictions = append(e.Contradictions, fills.Contradiction{Kind: fills.CountryContradiction,
			Text: fmt.Sprintf("our place is %s, MusicBrainz has %s", a.Home, e.MusicBrainz.Place)})
	}

	byField := linksByField(their)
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
	if len(e.Contradictions) > 0 && e.Place.Status != fills.Set {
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

// compareLinks finds our links that MusicBrainz has, ended or not, and those on
// a platform where it has current links but none of ours.
func compareLinks(ours []mbtool.LinkColumn, theirs []mbdump.ArtistURL) ([]fills.Contradiction, []string) {
	known := map[mbtool.Account]bool{}
	current := map[string][]string{}
	for _, link := range theirs {
		account, ok := mbtool.AccountOf(link.URL)
		if !ok {
			continue
		}
		known[account] = true
		if !link.Ended && account.Platform != "" && ownPage[link.Relation] {
			current[account.Platform] = append(current[account.Platform], link.URL)
		}
	}
	contradictions, agrees := []fills.Contradiction{}, []string{}
	// Two of our fields can hold accounts on one platform, such as an older page
	// as the website.
	confirmed := map[string]bool{}
	for _, column := range ours {
		if account, ok := mbtool.AccountOf(column.URL); ok && known[account] {
			agrees = append(agrees, column.Field)
			confirmed[account.Platform] = true
		}
	}
	for _, column := range ours {
		account, ok := mbtool.AccountOf(column.URL)
		if ok && !confirmed[account.Platform] && len(current[account.Platform]) > 0 {
			contradictions = append(contradictions, fills.Contradiction{Kind: column.Field,
				Text: fmt.Sprintf("we have %s, MusicBrainz has %s", column.URL, strings.Join(current[account.Platform], " and "))})
		}
	}
	return contradictions, agrees
}

// decideLink chooses among the links that MusicBrainz has for an empty column.
// The artist links job took the first in the order of the live service. The
// download does not hold that order, so several give no proposal here.
func decideLink(field string, theirs []theirLink) fills.Link {
	var ended, unusable, fits []theirLink
	accounts := map[mbtool.Account]bool{}
	endedValues := map[mbtool.Account]bool{}
	for _, l := range theirs {
		if l.ended {
			ended = append(ended, l)
			if account, ok := mbtool.AccountOf(l.raw); ok {
				endedValues[account] = true
			}
		}
	}
	for _, l := range theirs {
		if l.ended {
			continue
		}
		if l.value == "" {
			unusable = append(unusable, l)
			continue
		}
		account, _ := mbtool.AccountOf(l.value)
		// One page can be linked twice. If either says that it ended, it may have.
		if endedValues[account] {
			ended = append(ended, l)
			continue
		}
		if !accounts[account] {
			accounts[account] = true
			fits = append(fits, l)
		}
	}
	switch {
	case len(fits) == 1:
		return fills.Link{Field: field, Status: fills.Proposed, Value: fits[0].value, Found: raws(fits)}
	case len(fits) > 1:
		return fills.Link{Field: field, Status: fills.Several, Found: raws(fits)}
	case len(unusable) > 0:
		return fills.Link{Field: field, Status: fills.Invalid, Found: raws(unusable), Why: unusable[0].why}
	case len(ended) > 0:
		return fills.Link{Field: field, Status: fills.EndedOnly, Found: raws(ended)}
	}
	return fills.Link{Field: field, Status: fills.None}
}

// withholdInUse takes back each proposed link that another artist of ours has,
// or that is proposed for another as well: one of the two would be wrong, or the
// link is one of a group.
func withholdInUse(entries []fills.Entry, ours []*ourArtist) {
	users := map[mbtool.Account][]uint{}
	use := func(link string, artist uint) {
		if account, ok := mbtool.AccountOf(link); ok && !slices.Contains(users[account], artist) {
			users[account] = append(users[account], artist)
		}
	}
	for _, a := range ours {
		for _, column := range a.Links {
			use(column.URL, a.ID)
		}
	}
	for _, e := range entries {
		for _, l := range e.Links {
			use(l.Value, e.ArtistID)
		}
	}
	for _, e := range entries {
		for i := range e.Links {
			l := &e.Links[i]
			account, ok := mbtool.AccountOf(l.Value)
			if !ok {
				continue
			}
			var others []string
			for _, artist := range users[account] {
				if artist != e.ArtistID {
					others = append(others, fmt.Sprint(artist))
				}
			}
			if len(others) > 0 {
				l.Status, l.Value = fills.InUse, ""
				l.Why = "it is also the link of our artist " + strings.Join(others, ", ")
			}
		}
	}
}
