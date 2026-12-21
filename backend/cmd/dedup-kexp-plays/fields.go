package main

import (
	"psychic-homily-backend/internal/services/shared"
	"strings"
)

// Fill columns are KEXP's own data on each row, frozen at the row's first
// insert. They are not match data: an empty value on the kept row is filled
// from a removed copy, and a non-empty one is never overwritten. The names
// are the SQL column names; the apply step writes only these.
const (
	mbColumnRecording    = "musicbrainz_recording_id"
	mbColumnArtist       = "musicbrainz_artist_id"
	mbColumnRelease      = "musicbrainz_release_id"
	rawColumnTrackTitle  = "track_title"
	rawColumnAlbumTitle  = "album_title"
	rawColumnLabelName   = "label_name"
	rawColumnReleaseYear = "release_year"
	rawColumnRotation    = "rotation_status"
	rawColumnDJComment   = "dj_comment"
)

// mbColumns are the fill columns holding MusicBrainz ids.
var mbColumns = []string{mbColumnRecording, mbColumnArtist, mbColumnRelease}

// fillColumns lists every fill column in the order plans and summaries use.
var fillColumns = []string{
	mbColumnRecording, mbColumnArtist, mbColumnRelease,
	rawColumnTrackTitle, rawColumnAlbumTitle, rawColumnLabelName, rawColumnReleaseYear, rawColumnRotation, rawColumnDJComment,
}

// fillColumnsSQL selects the fill columns of radio_plays aliased p, in the
// shape fillValues scans. release_year is read as text so every fill column
// compares and moves the same way.
const fillColumnsSQL = `p.musicbrainz_recording_id, p.musicbrainz_artist_id, p.musicbrainz_release_id,
	p.track_title, p.album_title, p.label_name, p.release_year::text AS release_year, p.rotation_status, p.dj_comment`

// fillValues holds a row's fill columns. A nil or blank value is empty.
type fillValues struct {
	MusicbrainzRecordingID *string `gorm:"column:musicbrainz_recording_id"`
	MusicbrainzArtistID    *string `gorm:"column:musicbrainz_artist_id"`
	MusicbrainzReleaseID   *string `gorm:"column:musicbrainz_release_id"`
	TrackTitle             *string `gorm:"column:track_title"`
	AlbumTitle             *string `gorm:"column:album_title"`
	LabelName              *string `gorm:"column:label_name"`
	ReleaseYear            *string `gorm:"column:release_year"`
	RotationStatus         *string `gorm:"column:rotation_status"`
	DJComment              *string `gorm:"column:dj_comment"`
}

func (f *fillValues) field(column string) **string {
	switch column {
	case mbColumnRecording:
		return &f.MusicbrainzRecordingID
	case mbColumnArtist:
		return &f.MusicbrainzArtistID
	case mbColumnRelease:
		return &f.MusicbrainzReleaseID
	case rawColumnTrackTitle:
		return &f.TrackTitle
	case rawColumnAlbumTitle:
		return &f.AlbumTitle
	case rawColumnLabelName:
		return &f.LabelName
	case rawColumnReleaseYear:
		return &f.ReleaseYear
	case rawColumnRotation:
		return &f.RotationStatus
	case rawColumnDJComment:
		return &f.DJComment
	}
	return nil
}

// get returns the column's value, nil for an unknown column.
func (f fillValues) get(column string) *string {
	if p := f.field(column); p != nil {
		return *p
	}
	return nil
}

// set stores value in the column; an unknown column is ignored.
func (f *fillValues) set(column, value string) {
	if p := f.field(column); p != nil {
		v := value
		*p = &v
	}
}

func isFillColumn(column string) bool {
	var f fillValues
	return f.field(column) != nil
}

// Report-only columns: copies that differ in them are counted, and nothing
// moves. artist_name is never empty and the flags have no empty value.
const (
	reportColumnArtistName = "artist_name"
	reportColumnIsNew      = "is_new"
	reportColumnIsRequest  = "is_request"
	reportColumnIsLive     = "is_live_performance"
)

var reportColumns = []string{reportColumnArtistName, reportColumnIsNew, reportColumnIsRequest, reportColumnIsLive}

// reportValues holds a row's report-only columns.
type reportValues struct {
	ArtistName        string `gorm:"column:artist_name"`
	IsNew             bool   `gorm:"column:is_new"`
	IsRequest         bool   `gorm:"column:is_request"`
	IsLivePerformance bool   `gorm:"column:is_live_performance"`
}

func (r reportValues) value(column string) string {
	switch column {
	case reportColumnArtistName:
		return r.ArtistName
	case reportColumnIsNew:
		return boolText(r.IsNew)
	case reportColumnIsRequest:
		return boolText(r.IsRequest)
	case reportColumnIsLive:
		return boolText(r.IsLivePerformance)
	}
	return ""
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// fieldDifferences is what a decided play's copies disagree on outside the
// links, by column.
type fieldDifferences struct {
	// FilledFromNewest lists fill columns empty on the kept row where the
	// removed copies carry two or more different values; the most recently
	// created of them supplies the fill.
	FilledFromNewest []string
	// KeptValueStays lists fill columns where the kept row and a removed copy
	// carry different non-empty values; the kept row's value stays.
	KeptValueStays []string
	// ReportOnly lists report-only columns whose copies differ.
	ReportOnly []string
}

// compareFields reports how the kept row and the removed copies differ.
func compareFields(kept playCopy, removed []playCopy) fieldDifferences {
	var d fieldDifferences
	for _, col := range fillColumns {
		keptValue := normalized(kept.get(col))
		copyValues := map[string]bool{}
		differsFromKept := false
		for _, r := range removed {
			if v := normalized(r.get(col)); v != "" {
				copyValues[v] = true
				differsFromKept = differsFromKept || v != keptValue
			}
		}
		switch {
		case keptValue == "" && len(copyValues) > 1:
			d.FilledFromNewest = append(d.FilledFromNewest, col)
		case keptValue != "" && differsFromKept:
			d.KeptValueStays = append(d.KeptValueStays, col)
		}
	}
	for _, col := range reportColumns {
		for _, r := range removed {
			if r.value(col) != kept.value(col) {
				d.ReportOnly = append(d.ReportOnly, col)
				break
			}
		}
	}
	return d
}

// newerCopy reports whether a was created after b: by created_at, then by the
// higher row id. Each copy was frozen at its own first insert, so the newest
// carries KEXP's latest record.
func newerCopy(a, b playCopy) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.RowID > b.RowID
}

func normalized(v *string) string { return strings.TrimSpace(shared.DerefOrEmpty(v)) }

func blank(v *string) bool { return normalized(v) == "" }
