package main

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/internal/services/mbdump"
)

func TestOurLabels(t *testing.T) {
	ours := []albums.OurLabel{{LabelID: 1, Name: "Sun Records"}, {LabelID: 2, Name: "Domino Recording Co."}, {LabelID: 3, Name: "4AD"}, {LabelID: 4, Name: "Warp Records"},
		{LabelID: 5, Name: "Twin"}, {LabelID: 6, Name: "TWIN"}, {LabelID: 7, Name: "Lost Inc."},
		{LabelID: 8, Name: "Moon Records"}, {LabelID: 9, Name: "Moon"}, {LabelID: 10, Name: "Bandcamp"}, {LabelID: 11, Name: "Post Haste"}}
	l := newOurLabels(ours)
	theirs := []mbdump.Label{{MBID: "a", Name: "Sun Records"}, {MBID: "b", Name: "Sun"}, {MBID: "c", Name: "Domino"}, {MBID: "d", Name: "Domino"},
		{MBID: "e", Name: "4AD"}, {MBID: "f", Name: "4ad"}, {MBID: "g", Name: "Warp"}, {MBID: "h", Name: "WARP Records"}, {MBID: "i", Name: "Warp Records"}, {MBID: "j", Name: "Twin"},
		{MBID: "k", Name: "Moon Records"}, {MBID: "l", Name: "Bandcamp"}, {MBID: "m", Name: "Post Haste", Type: "Distributor"}}
	for _, t2 := range theirs {
		assert.True(t, l.isLike(t2.Name), t2.Name)
	}
	for _, name := range []string{"", "Sunny Records", "Records", "Domino Rally", "[no label]"} {
		assert.False(t, l.isLike(name), name)
	}
	got := map[string][]string{}
	for id, matches := range l.match(theirs) {
		for _, m := range matches {
			got[id] = append(got[id], fmt.Sprint(m.LabelID, " ", m.Likeness))
		}
	}
	assert.Equal(t, map[string][]string{
		"a": {"1 same_name"},
		"c": {"2 near_name"}, "d": {"2 near_name"},
		"e": {"3 name_twin"}, "f": {"3 name_twin"},
		"g": {"4 near_name"}, "h": {"4 name_twin"}, "i": {"4 name_twin"},
		"j": {"5 name_twin", "6 name_twin"},
		"k": {"8 same_name"}, "l": {"10 other_kind"}, "m": {"11 other_kind"},
	}, got)
}

func TestLabelOf(t *testing.T) {
	sun, moon := albums.OurLabel{LabelID: 1, Name: "Sun Records"}, albums.OurLabel{LabelID: 2, Name: "Moon"}
	matches := map[string][]albums.LabelMatch{
		"sun": {{OurLabel: sun, MBID: "sun", Name: "Sun Records", Likeness: albums.SameName}}, "moon": {{OurLabel: moon, MBID: "moon", Name: "Moon", Likeness: albums.SameName}},
		"twin": {{OurLabel: moon, MBID: "twin", Name: "Moon", Likeness: albums.NameTwin}},
	}
	of := func(labels ...mbdump.PressingLabel) albums.Label {
		return labelOf([]*mbdump.Pressing{{}, {Labels: labels}, {Labels: labels}}, matches, func(name string) bool { return name == "The Act" })
	}
	one := func(id string) mbdump.PressingLabel { return mbdump.PressingLabel{MBID: id, Name: "a " + id} }

	got := of(one("sun"), one("z"), one("b"), mbdump.PressingLabel{CatalogNumber: "X 1"}, mbdump.PressingLabel{MBID: "n", Name: "[no label]"},
		mbdump.PressingLabel{MBID: "d", Name: "D", Type: "Distributor"}, mbdump.PressingLabel{MBID: "s", Name: "The Act"})
	assert.Equal(t, albums.Label{State: albums.OneLabel, Proposed: &sun, Candidates: matches["sun"], WithoutPage: []string{"a b", "a z"}}, got)
	for state, labels := range map[albums.LabelState][]mbdump.PressingLabel{
		albums.SeveralLabels: {one("sun"), one("twin")}, albums.UncertainLabel: {one("twin")}, albums.NoLabelOfOurs: {one("z")},
	} {
		got := of(labels...)
		assert.Equal(t, state, got.State)
		assert.Nil(t, got.Proposed)
	}
}
