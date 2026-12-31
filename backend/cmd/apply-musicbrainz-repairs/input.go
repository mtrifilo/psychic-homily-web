package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// entry is what the reviewed plan says about one artist that is matched to
// another act.
type entry struct {
	ArtistID uint   `json:"id"`
	Name     string `json:"name"`
	// MBID is the wrong MusicBrainz id.
	MBID string `json:"mbid"`
	// Releases are the ids of ours that came from the other act.
	Releases []uint `json:"releases"`
	// PlaceBefore and PlaceAfter are city, state and country, with null for one
	// that is empty.
	PlaceBefore []*string `json:"place_before"`
	PlaceAfter  []*string `json:"place_after"`
	// Links has for a link field the value before and after, null for an empty one.
	Links map[string][]*string `json:"links"`

	// The rest is for the person who reviews the plan. Nothing reads it.
	Match string  `json:"match"`
	Why   string  `json:"why"`
	Desc  string  `json:"desc"`
	Soon  *string `json:"soon"`
	Mixed bool    `json:"mixed"`
}

// input is a plan file.
type input struct {
	entries []entry
	// digest names the content of the file.
	digest string
}

// readStrict decodes a file that a person reviewed, and gives a digest that names
// its content.
func readStrict(path, what string, into any) (digest string, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if err := mbtool.DecodeStrict(bytes.NewReader(raw), into); err != nil {
		return "", fmt.Errorf("%s is not a %s: %w", path, what, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8]), nil
}

func readInput(path string) (in input, err error) {
	if in.digest, err = readStrict(path, "plan of repairs", &in.entries); err != nil {
		return input{}, err
	}
	if len(in.entries) == 0 {
		return input{}, fmt.Errorf("%s has no artist", path)
	}
	artists, releases, newLinks := map[uint]bool{}, map[uint]uint{}, map[mbtool.Account]uint{}
	for i := range in.entries {
		e := &in.entries[i]
		if err := e.check(artists, releases, newLinks); err != nil {
			return input{}, fmt.Errorf("%s, entry %d, artist %d: %w", path, i+1, e.ArtistID, err)
		}
	}
	// The link would be skipped, since the other artist still has it, and written by
	// a second run of the same plan.
	for i, e := range in.entries {
		for _, field := range mbtool.SortedKeys(e.Links) {
			page, ok := pageOfStored(field, e.Links[field][0])
			if to := newLinks[page]; ok && to != 0 && to != e.ArtistID {
				return input{}, fmt.Errorf("%s, entry %d, artist %d, %s: artist %d would get this link; move it in a second plan", path, i+1, e.ArtistID, field, to)
			}
		}
	}
	return in, nil
}

// check refuses an entry with a value that we would not store, or one that says
// the same thing twice. The maps hold what the entries before it named.
func (e *entry) check(artists map[uint]bool, releases map[uint]uint, newLinks map[mbtool.Account]uint) error {
	switch {
	case e.ArtistID == 0 || strings.TrimSpace(e.Name) == "":
		return errors.New("it names no artist")
	case artists[e.ArtistID]:
		return errors.New("the artist is there twice")
	case !utils.IsValidMBID(e.MBID) || mbdump.IDKey(e.MBID) != e.MBID:
		return fmt.Errorf("%q is no MusicBrainz id in lower case", e.MBID)
	case e.Releases == nil || e.Links == nil:
		return errors.New(`it lacks "releases" or "links"; write [] and {} for none`)
	}
	artists[e.ArtistID] = true
	for _, id := range e.Releases {
		if other, twice := releases[id]; twice {
			return fmt.Errorf("release %d is already listed for artist %d", id, other)
		}
		if id == 0 {
			return errors.New("0 is no release")
		}
		releases[id] = e.ArtistID
	}
	for _, field := range mbtool.SortedKeys(e.Links) {
		pair := e.Links[field]
		if !slices.Contains(fills.LinkFields, field) || len(pair) != 2 {
			return fmt.Errorf("links: %q is no link field with the value before and after", field)
		}
		if err := checkPair(pair[0], pair[1]); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		if equal(pair[0], pair[1]) {
			return fmt.Errorf("%s: the value stays the same", field)
		}
		if pair[1] == nil {
			continue
		}
		check := fills.CheckPageLink
		if field == "facebook" && numberedProfile.MatchString(*pair[1]) {
			check = fills.CheckLink
		}
		if err := check(field, *pair[1]); err != nil {
			return err
		}
		page, _ := pageOf(*pair[1])
		if other, twice := newLinks[page]; twice && other != e.ArtistID {
			return fmt.Errorf("%s: artist %d would get the same link", field, other)
		}
		newLinks[page] = e.ArtistID
	}
	if len(e.PlaceBefore) != len(placeParts) || len(e.PlaceAfter) != len(placeParts) {
		return errors.New("a place has to be [city, state, country]")
	}
	for i, column := range placeParts {
		before, after := e.PlaceBefore[i], e.PlaceAfter[i]
		if err := checkPair(before, after); err != nil {
			return fmt.Errorf("%s: %w", column, err)
		}
		// A part that stays can be one we would write another way today.
		if after == nil || equal(before, after) {
			continue
		}
		if err := fills.CheckPlacePart(column, *after); err != nil {
			return err
		}
	}
	return nil
}

func checkPair(before, after *string) error {
	if before != nil && strings.TrimSpace(*before) == "" {
		return errors.New("the value before is blank; write null for an empty one")
	}
	if after != nil && (*after == "" || strings.TrimSpace(*after) != *after) {
		return fmt.Errorf("the new value %q is empty or has space around it", *after)
	}
	return nil
}

// equal compares two values, where nil is NULL.
func equal[T comparable](a, b *T) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// numberedProfile is the address of a Facebook page without a name, as a plan may
// give it. A person who reviewed the plan has opened it; the reports, which nobody
// opens link by link, refuse every address with a query.
var numberedProfile = regexp.MustCompile(`^https://www\.facebook\.com/profile\.php\?id=[0-9]+$`)

var onlyDigits = regexp.MustCompile(`^[0-9]+$`)

// pageOf is fills.PageAccount that knows a numbered Facebook page too, however it
// is spelled.
func pageOf(link string) (mbtool.Account, bool) {
	if u, err := url.Parse(strings.TrimSpace(link)); err == nil && fills.ProfileHosts["facebook"].MatchString(strings.ToLower(u.Hostname())) &&
		strings.EqualFold(strings.Trim(u.Path, "/"), "profile.php") && onlyDigits.MatchString(u.Query().Get("id")) {
		return mbtool.Account{Platform: "Facebook", ID: "profile.php?id=" + u.Query().Get("id")}, true
	}
	return fills.PageAccount(link)
}
