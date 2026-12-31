package mbdump

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

const labelOldID = "40000000-0000-4000-8000-0000000000a2"

func labelDump() mbdumptest.Dump {
	d := albumDump()
	d.Areas = []mbdumptest.Area{{ID: 5, Name: "Brooklyn", Type: mbdumptest.City}}
	d.Labels = []mbdumptest.Label{
		{ID: 21, MBID: labelAID, Name: "Sun", Type: mbdumptest.OriginalProduction, Comment: "the US one", Area: 5, BeginYear: 1983, EndYear: 1999, Ended: true},
		{ID: 22, MBID: labelBID, Name: "Moon"},
	}
	d.MergedLabels = map[string]int{labelOldID: 22}
	return d
}

func findLabels(t *testing.T, dir, name string, mbids ...string) (*FoundLabels, error) {
	t.Helper()
	dump, err := Open(dir)
	require.NoError(t, err)
	return dump.FindLabels(context.Background(), func(n string) bool { return n == name }, mbids)
}

func TestFindLabels(t *testing.T) {
	dir := mbdumptest.Write(t, labelDump())
	sun := LabelDetail{Label: Label{MBID: labelAID, Name: "Sun", Type: "Original Production", Disambiguation: "the US one"}, Area: "Brooklyn", BeginYear: 1983, EndYear: 1999, Ended: true}
	moon := LabelDetail{Label: Label{MBID: labelBID, Name: "Moon"}}

	got, err := findLabels(t, dir, "Sun")
	require.NoError(t, err)
	assert.Equal(t, []LabelDetail{sun}, got.Labels)
	assert.Empty(t, got.Current)

	got, err = findLabels(t, dir, "Sun", strings.ToUpper(labelOldID), labelAID, nobodyID)
	require.NoError(t, err)
	assert.Equal(t, []LabelDetail{sun, moon}, got.Labels, "by name, and by the old id of a merged one, each once")
	assert.Equal(t, map[string]string{labelOldID: labelBID, labelAID: labelAID}, got.Current)
}

func TestFindLabels_RefusesALostRow(t *testing.T) {
	dir := mbdumptest.Write(t, labelDump())
	mbdumptest.WriteTable(t, dir, "area", "6\t\\N\tElsewhere"+strings.Repeat("\t\\N", 11)+"\n")
	_, err := findLabels(t, dir, "Sun")
	require.ErrorContains(t, err, "names row 5 of table area")

	dir = mbdumptest.Write(t, labelDump())
	mbdumptest.WriteTable(t, dir, "label_gid_redirect", labelOldID+"\t77\t\\N\n")
	_, err = findLabels(t, dir, "Sun")
	require.ErrorContains(t, err, "names row 77 of table label,")
}

func TestReleaseGroupsOnLabels(t *testing.T) {
	dump, err := Open(mbdumptest.Write(t, albumDump()))
	require.NoError(t, err)
	groups, rows, err := dump.ReleaseGroupsOnLabels(context.Background(), []string{strings.ToUpper(labelAID)})
	require.NoError(t, err)
	assert.Equal(t, []string{albumID, otherAlbum}, groups, "whatever the status of the pressing")
	assert.Len(t, rows, 5)
	groups, _, err = dump.ReleaseGroupsOnLabels(context.Background(), nil)
	require.NoError(t, err)
	assert.Empty(t, groups)
}
