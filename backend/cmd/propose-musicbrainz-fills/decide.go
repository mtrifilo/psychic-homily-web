package main

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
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
		out := fills.LeftOut{ArtistID: a.ID, Name: a.Name, ID: a.MBID, NextShow: a.NextShow}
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
	e.Place = decidePlace(a.Home, placeOfArtist(their))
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

// pageAccount reads a link of ours or of theirs for whose page it is on, which
// for Bandcamp an album says as well. ok is false for a page of a platform that
// belongs to no account, such as a short link.
func pageAccount(link string) (a mbtool.Account, ok bool) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return a, false
	}
	host := strings.ToLower(u.Hostname())
	if utils.IsBandcampArtistHost(host) {
		link = "https://" + host
	}
	if a, ok = mbtool.AccountOf(link); !ok || a.Platform == "" {
		return a, ok
	}
	if !slices.ContainsFunc(platformFields, func(field string) bool { return profileHosts[field].MatchString(host) }) {
		return a, false
	}
	switch a.Platform {
	case "Bandcamp":
		return a, !bandcampOwn[a.ID]
	case "Instagram", "Facebook", "Twitter", "SoundCloud":
		return a, !platformPages[a.ID]
	}
	return a, true
}

// facebookPageID matches the Facebook names that hold the number of a page. The
// same page can have a name without it.
var facebookPageID = regexp.MustCompile(`(^|-)[0-9]{8,}$`)

// compareLinks notes in e which of our links MusicBrainz has, ended or not, and
// which are on a platform where it has current profiles but none of ours. An
// album of ours on a label's Bandcamp page counts as such, since nothing shows
// whose page it is. What cannot be told is noted as not compared.
func compareLinks(e *fills.Entry, ours []mbtool.LinkColumn, theirs []mbdump.ArtistURL, byField map[string][]theirLink) {
	e.Contradictions, e.Agrees, e.NotCompared = []fills.Contradiction{}, []string{}, []string{}
	known := map[mbtool.Account]bool{}
	for _, link := range theirs {
		if account, ok := mbtool.AccountOf(link.URL); ok && account.Platform == "" {
			known[account] = true
		}
	}
	current, pageIDs := map[string][]string{}, map[string]bool{}
	for _, field := range platformFields {
		for _, l := range byField[field] {
			account, ok := mbtool.AccountOf(l.page)
			if !ok {
				continue
			}
			known[account] = true
			if l.value != "" && !l.ended {
				current[account.Platform] = append(current[account.Platform], l.raw)
				pageIDs[account.Platform] = pageIDs[account.Platform] || field == "facebook" && facebookPageID.MatchString(account.ID)
			}
		}
	}
	// Two of our fields can hold accounts on one platform, such as an older page
	// as the website.
	confirmed := map[string]bool{}
	for _, column := range ours {
		if account, ok := pageAccount(column.URL); ok && known[account] {
			e.Agrees = append(e.Agrees, column.Field)
			confirmed[account.Platform] = true
		}
	}
	for _, column := range ours {
		account, ok := pageAccount(column.URL)
		switch {
		case column.Value == "" || ok && (account.Platform == "" || confirmed[account.Platform]):
		case ok && len(current[account.Platform]) > 0:
			if account.Platform == "Facebook" && (pageIDs[account.Platform] || facebookPageID.MatchString(account.ID)) {
				e.NotCompared = append(e.NotCompared, column.Field)
				continue
			}
			e.Contradictions = append(e.Contradictions, fills.Contradiction{Kind: column.Field,
				Text: fmt.Sprintf("we have %s, MusicBrainz has %s", column.URL, strings.Join(current[account.Platform], " and "))})
		case slices.ContainsFunc(byField[column.Field], func(l theirLink) bool {
			// A YouTube handle, id and name of one channel do not show that they are one.
			return !l.ended && !l.otherKind && (!ok || l.value == "" || column.Field == "youtube")
		}):
			e.NotCompared = append(e.NotCompared, column.Field)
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
		if account, ok := mbtool.AccountOf(l.page); ok && l.ended {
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
		account, ok := pageAccount(l.raw)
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
	case len(accounts) == 1 && slices.ContainsFunc(fits, func(l theirLink) bool { return l.shared }):
		return result(fills.Shared, "MusicBrainz has it at another artist too", fits)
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
			if account, ok := pageAccount(column.URL); ok && !slices.Contains(stored[account], a.ID) {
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
