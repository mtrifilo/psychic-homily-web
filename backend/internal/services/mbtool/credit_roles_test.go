package mbtool

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
)

func creditOf(joins ...string) []mbdump.CreditedArtist {
	credits := []mbdump.CreditedArtist{}
	for _, join := range joins {
		credits = append(credits, mbdump.CreditedArtist{JoinPhrase: join})
	}
	return credits
}

func TestReadCredit(t *testing.T) {
	main, featured := catalogm.ArtistReleaseRoleMain, catalogm.ArtistReleaseRoleFeatured
	for name, tc := range map[string]struct {
		joins []string
		want  []CreditRole
	}{
		"one name": {[]string{""}, []CreditRole{{main, ""}}},
		"equals":   {[]string{", ", " & ", ""}, []CreditRole{{main, ","}, {main, ","}, {main, "&"}}},
		"a guest":  {[]string{" & ", " feat. ", ""}, []CreditRole{{main, "&"}, {main, "&"}, {featured, "feat."}}},
		"everybody after a guest word": {[]string{" Featuring ", " & ", " / ", ""},
			[]CreditRole{{main, "featuring"}, {featured, "featuring"}, {featured, "featuring"}, {featured, "featuring"}}},
		"the first guest word decides": {[]string{" ft. ", " feat. ", ""}, []CreditRole{{main, "ft."}, {featured, "ft."}, {featured, "ft."}}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, CreditReading{Roles: tc.want}, ReadCredit(creditOf(tc.joins...)))
		})
	}
}

func TestReadCredit_EveryListedWordInAnyCaseAndSpacing(t *testing.T) {
	for _, join := range []string{"&", " & ", ",", ", ", "/", " / ", " and ", " AND ", " vs. ", " Vs. ", " x ", " X ", " × ", "+", " | ", "|", " meets ", "\u00a0Meets  "} {
		r := ReadCredit(creditOf(join, ""))
		require.Len(t, r.Roles, 2, join)
		assert.Equal(t, catalogm.ArtistReleaseRoleMain, r.Roles[1].Role, join)
	}
	for _, join := range []string{" feat. ", " Feat. ", " featuring ", " FT. "} {
		assert.Equal(t, catalogm.ArtistReleaseRoleFeatured, ReadCredit(creditOf(join, "")).Roles[1].Role, join)
	}
}

func TestReadCredit_AnUnclearWordAnywhereLeavesNobodyARole(t *testing.T) {
	for name, tc := range map[string]struct {
		joins []string
		word  string
	}{
		"between two names":     {[]string{" with ", ""}, "with"},
		"in the middle":         {[]string{" & ", " Presents ", " & ", ""}, "presents"},
		"after a guest word":    {[]string{" feat. ", " with ", ""}, "with"},
		"no text":               {[]string{"", ""}, ""},
		"two listed words":      {[]string{", and ", ""}, ", and"},
		"a guest in brackets":   {[]string{" (feat. ", ")"}, "(feat."},
		"after an unconfirmed":  {[]string{"; ", " with ", ""}, "with"},
		"after the last name":   {[]string{" & ", " & friends"}, "& friends"},
		"listed, with no other": {[]string{" & "}, "&"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, CreditReading{HeldWord: tc.word}, ReadCredit(creditOf(tc.joins...)))
		})
	}
}

func TestReadCredit_UnconfirmedWords(t *testing.T) {
	r := ReadCredit(creditOf("; ", " | ", ""))
	assert.Nil(t, r.Roles, "who reads only the roles gives none")
	assert.Equal(t, ";", r.HeldWord)
	assert.Equal(t, CreditRole{catalogm.ArtistReleaseRoleMain, "|"}, r.RolesIfConfirmed[2])
}

func TestJoinsNames(t *testing.T) {
	for text, want := range map[string]bool{" & ": true, " With ": true, "|": true, " feat. ": true, ", and ": true, " vs ": true, " presents ": false, "": false, " trio & ": false} {
		assert.Equal(t, want, JoinsNames(text), text)
	}
}
