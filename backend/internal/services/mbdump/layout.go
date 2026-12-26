package mbdump

// schemaSequence is the MusicBrainz schema version the positions below are
// for. A new version means checking every one of them.
const schemaSequence = "31"

// stampLayout is how the TIMESTAMP file writes the time of the export.
const stampLayout = "2006-01-02 15:04:05.999999999-07"

var (
	artistTable         = table{name: "artist", columns: 19}
	artistRedirectTable = table{name: "artist_gid_redirect", columns: 3}
	artistArtistTable   = table{name: "l_artist_artist", columns: 9}
	linkTable           = table{name: "link", columns: 11}
	linkTypeTable       = table{name: "link_type", columns: 16}
)

const (
	artistID  = 0
	artistGID = 1

	artistRedirectGID   = 0
	artistRedirectNewID = 1

	artistArtistLink    = 1
	artistArtistEntity0 = 2
	artistArtistEntity1 = 3

	linkID    = 0
	linkType  = 1
	linkEnded = 10

	linkTypeID  = 0
	linkTypeGID = 3
)
