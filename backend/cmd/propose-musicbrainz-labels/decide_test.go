package main

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbdump"
)

func TestReadPressings(t *testing.T) {
	d := func(parts ...int) mbdump.Date {
		parts = append(parts, 0, 0, 0)
		return mbdump.Date{Year: parts[0], Month: parts[1], Day: parts[2]}
	}
	type pressing struct {
		date  mbdump.Date
		label string
	}
	for name, test := range map[string]struct {
		pressings []pressing
		want      albumlabels.Position
		from      string
	}{
		"on the first":                         {[]pressing{{d(2001, 5, 2), "ours"}, {d(2003), "other"}}, albumlabels.First, "2001-05-02"},
		"on the same day as another":           {[]pressing{{d(2001, 5, 2), "ours"}, {d(2001, 5, 2), "other"}}, albumlabels.First, "2001-05-02"},
		"on every one, without a date":         {[]pressing{{d(), "ours"}}, albumlabels.First, ""},
		"on every one, one without a date":     {[]pressing{{d(2001), "ours"}, {d(), "ours"}}, albumlabels.First, "2001"},
		"first of the dated, another undated":  {[]pressing{{d(2001), "ours"}, {d(), "other"}}, albumlabels.First, "2001"},
		"a day later":                          {[]pressing{{d(2001, 5, 3), "ours"}, {d(2001, 5, 2), "other"}}, albumlabels.Later, "2001-05-03"},
		"a later year":                         {[]pressing{{d(2009), "ours"}, {d(2001, 5, 2), "other"}}, albumlabels.Later, "2009"},
		"a later month, of a year with a day":  {[]pressing{{d(2001, 6), "ours"}, {d(2001, 5, 2), "other"}}, albumlabels.Later, "2001-06"},
		"the year of the first":                {[]pressing{{d(2001), "ours"}, {d(2001, 5, 2), "other"}}, albumlabels.Unclear, "2001"},
		"the month of the first":               {[]pressing{{d(2001, 5), "ours"}, {d(2001, 5, 2), "other"}}, albumlabels.Unclear, "2001-05"},
		"another in the year of ours":          {[]pressing{{d(2001, 12, 1), "ours"}, {d(2001), "other"}}, albumlabels.Unclear, "2001-12-01"},
		"another in the same year, no more":    {[]pressing{{d(2001), "ours"}, {d(2001), "other"}}, albumlabels.Unclear, "2001"},
		"another in a later month":             {[]pressing{{d(2001, 5), "ours"}, {d(2001, 6), "other"}}, albumlabels.First, "2001-05"},
		"undated":                              {[]pressing{{d(), "ours"}, {d(2001), "other"}}, albumlabels.Unclear, ""},
		"later, and one undated":               {[]pressing{{d(2009), "ours"}, {d(), "ours"}, {d(2001), "other"}}, albumlabels.Unclear, "2009"},
		"no date on any":                       {[]pressing{{d(), "ours"}, {d(), "other"}}, albumlabels.Unclear, ""},
		"later than one that names no label":   {[]pressing{{d(2009), "ours"}, {d(2001), ""}}, albumlabels.Unclear, "2009"},
		"later than one said to have no label": {[]pressing{{d(2009), "ours"}, {d(2001), "[no label]"}}, albumlabels.Later, "2009"},
	} {
		var pressings []*mbdump.Pressing
		for i, p := range test.pressings {
			pressing := &mbdump.Pressing{MBID: strconv.Itoa(i), Date: p.date, Status: mbdump.StatusOfficial}
			if p.label != "" {
				pressing.Labels = []mbdump.PressingLabel{{MBID: p.label, Name: p.label}}
			}
			pressings = append(pressings, pressing)
		}
		position, e := readPressings(pressings, []string{"ours", "ours too"})
		assert.Equal(t, test.want, position, name)
		assert.Equal(t, test.from, e.OnLabelFrom, name)
		assert.Equal(t, "0", e.PressingID, name)
	}
}

func TestReadPressings_CountsUndatedOthers(t *testing.T) {
	on := func(id string) []mbdump.PressingLabel { return []mbdump.PressingLabel{{MBID: id, Name: id}} }
	position, e := readPressings([]*mbdump.Pressing{{MBID: "a", Date: mbdump.Date{Year: 2001}, Labels: on("ours")}, {MBID: "b", Labels: on("other")}, {MBID: "c", Labels: on("ours")}}, []string{"ours"})
	assert.Equal(t, []any{albumlabels.First, 1}, []any{position, e.UndatedOthers})
}

func TestReadPressings_Evidence(t *testing.T) {
	on := func(id, number string) mbdump.PressingLabel {
		return mbdump.PressingLabel{MBID: id, Name: "the " + id, CatalogNumber: number}
	}
	_, e := readPressings([]*mbdump.Pressing{
		{MBID: "c", Date: mbdump.Date{Year: 2002}, Labels: []mbdump.PressingLabel{on("ours too", "THREE")}},
		{MBID: "b", Date: mbdump.Date{Year: 2001}, Labels: []mbdump.PressingLabel{on("ours", "TWO")}},
		{MBID: "a", Date: mbdump.Date{Year: 2001}, Labels: []mbdump.PressingLabel{on("other", "X"), on("ours", "[none]"), on("ours", "ONE")}},
		{MBID: "d", Date: mbdump.Date{Year: 2001}, Labels: []mbdump.PressingLabel{{CatalogNumber: "Y"}}},
	}, []string{"ours", "ours too"})
	assert.Equal(t, albumlabels.Evidence{Labels: []string{"ours", "ours too"}, Pressings: 4, OnLabel: 3, Earliest: "2001", OnLabelFrom: "2001",
		EarliestLabels: []string{"the other", "the ours"}, PressingID: "a", CatalogNumber: "ONE"}, e)
}
