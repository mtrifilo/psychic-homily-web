package mbdump

// schemaSequence is the MusicBrainz schema version the positions below are
// for. A new version means checking every one of them.
const schemaSequence = "31"

// stampLayout is how the TIMESTAMP file writes the time of the export.
const stampLayout = "2006-01-02 15:04:05.999999999-07"

var (
	artistTable         = table{name: "artist", columns: 19}
	artistTypeTable     = table{name: "artist_type", columns: 6}
	artistRedirectTable = table{name: "artist_gid_redirect", columns: 3}
	artistArtistTable   = table{name: "l_artist_artist", columns: 9}
	linkTable           = table{name: "link", columns: 11}
	linkTypeTable       = table{name: "link_type", columns: 16}

	releaseGroupTable         = table{name: "release_group", columns: 8}
	releaseGroupRedirectTable = table{name: "release_group_gid_redirect", columns: 3}
	releaseTable              = table{name: "release", columns: 14}
	releaseStatusTable        = table{name: "release_status", columns: 6}
	releaseLabelTable         = table{name: "release_label", columns: 5}
	labelTable                = table{name: "label", columns: 16}
	labelTypeTable            = table{name: "label_type", columns: 6}
	labelRedirectTable        = table{name: "label_gid_redirect", columns: 3}
	artistCreditTable         = table{name: "artist_credit", columns: 7}
	artistCreditNameTable     = table{name: "artist_credit_name", columns: 5}

	releaseCountryTable        = table{name: "release_country", columns: 5}
	releaseUnknownCountryTable = table{name: "release_unknown_country", columns: 4}

	releaseGroupPrimaryTypeTable       = table{name: "release_group_primary_type", columns: 6}
	releaseGroupSecondaryTypeTable     = table{name: "release_group_secondary_type", columns: 6}
	releaseGroupSecondaryTypeJoinTable = table{name: "release_group_secondary_type_join", columns: 3}

	artistAliasTable = table{name: "artist_alias", columns: 16}
	areaTable        = table{name: "area", columns: 14}
	areaTypeTable    = table{name: "area_type", columns: 6}
	areaAreaTable    = table{name: "l_area_area", columns: 9}
	artistURLTable   = table{name: "l_artist_url", columns: 9}
	urlTable         = table{name: "url", columns: 5}
)

const (
	artistID        = 0
	artistGID       = 1
	artistName      = 2
	artistEndYear   = 7
	artistType      = 10
	artistArea      = 11
	artistComment   = 13
	artistEnded     = 16
	artistBeginArea = 17

	artistAliasArtist = 1
	artistAliasName   = 2

	areaID   = 0
	areaName = 2
	areaType = 3

	// The tables that link two entities have these in common.
	pairLink    = 1
	pairEntity0 = 2
	pairEntity1 = 3

	urlID   = 0
	urlText = 2

	artistRedirectGID   = 0
	artistRedirectNewID = 1

	linkID    = 0
	linkType  = 1
	linkEnded = 10

	linkTypeID   = 0
	linkTypeGID  = 3
	linkTypeName = 6

	releaseGroupID           = 0
	releaseGroupGID          = 1
	releaseGroupName         = 2
	releaseGroupArtistCredit = 3
	releaseGroupPrimaryType  = 4

	secondaryTypeJoinReleaseGroup = 0
	secondaryTypeJoinType         = 1

	releaseGroupRedirectGID   = 0
	releaseGroupRedirectNewID = 1

	releaseID           = 0
	releaseGID          = 1
	releaseName         = 2
	releaseArtistCredit = 3
	releaseReleaseGroup = 4
	releaseStatus       = 5

	releaseCountryRelease = 0
	releaseCountryYear    = 2

	releaseUnknownCountryRelease = 0
	releaseUnknownCountryYear    = 1

	releaseLabelRelease       = 1
	releaseLabelLabel         = 2
	releaseLabelCatalogNumber = 3

	labelID        = 0
	labelGID       = 1
	labelName      = 2
	labelBeginYear = 3
	labelEndYear   = 6
	labelType      = 10
	labelArea      = 11
	labelComment   = 12
	labelEnded     = 15

	labelRedirectGID   = 0
	labelRedirectNewID = 1

	artistCreditID          = 0
	artistCreditArtistCount = 2

	artistCreditNameCredit     = 0
	artistCreditNamePosition   = 1
	artistCreditNameArtist     = 2
	artistCreditNameName       = 3
	artistCreditNameJoinPhrase = 4

	// The tables that only name a status or a type have these in common.
	kindID   = 0
	kindName = 1
)
