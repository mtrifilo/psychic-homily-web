package mbdump

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

func TestMergedArtistIDs(t *testing.T) {
	dir := mbdumptest.Write(t, namesakeDump())
	dump, err := Open(dir)
	require.NoError(t, err)

	merged, err := dump.MergedArtistIDs(context.Background(), []string{strings.ToUpper(lunaID), moonID})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{lunaID: {lunaOldID}}, merged, "only the ids asked for, and none without an old id")

	for _, id := range []string{"50000000-0000-4000-8000-0000000000ff", lunaOldID} {
		_, err = dump.MergedArtistIDs(context.Background(), []string{lunaID, id})
		require.ErrorContains(t, err, id+" is no artist's current id", "an unknown id, and one that is itself merged away")
	}

	require.NoError(t, os.Remove(filepath.Join(dir, "mbdump", "artist_gid_redirect")))
	_, err = dump.MergedArtistIDs(context.Background(), []string{lunaID})
	require.ErrorContains(t, err, "lacks tables this needs: artist_gid_redirect")
}
