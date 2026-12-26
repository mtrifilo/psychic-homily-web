package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/pipeline"
)

// validateDumpOptions refuses flags that do not fit together. --dump and
// --from-report with an empty value are refused, not taken for their absence,
// which would turn the run into one against MusicBrainz or the database.
func validateDumpOptions(opts options) error {
	refuse := func(why string, names ...string) error {
		for _, name := range names {
			if opts.given[name] {
				return fmt.Errorf("--%s does not go with %s", name, why)
			}
		}
		return nil
	}
	switch {
	case opts.given["dump"] && opts.dumpDir == "":
		return errors.New("--dump needs the directory of an unpacked MusicBrainz download")
	case opts.given["from-report"] && opts.fromReport == "":
		return errors.New("--from-report needs the JSON file of an earlier report")
	case opts.fromReport != "" && opts.dumpDir == "":
		return errors.New("--from-report goes with --dump")
	case opts.dumpDir == "":
		return nil
	}
	if err := refuse("--dump, which sends nothing to MusicBrainz", "cache-dir", "pace", "musicbrainz-base-url"); err != nil {
		return err
	}
	if opts.fromReport == "" {
		return nil
	}
	return refuse("--from-report, which covers the earlier report's artists in its order and reads no database", "env", "limit", "order")
}

// snapshotSource loads our side of the report and says where it is from.
type snapshotSource func() (*snapshot, string, error)

func databaseSource(database *gorm.DB, order, target string) snapshotSource {
	return func() (*snapshot, string, error) {
		snap, err := loadSnapshot(database, order)
		return snap, target, err
	}
}

func reportSource(path string) snapshotSource {
	return func() (*snapshot, string, error) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, "", fmt.Errorf("reading the earlier report: %w", err)
		}
		var earlier labelreport.Report
		if err := json.Unmarshal(raw, &earlier); err != nil {
			return nil, "", fmt.Errorf("the earlier report %s is not a report's JSON: %w", path, err)
		}
		snap, err := snapshotFromReport(earlier)
		if err != nil {
			return nil, "", fmt.Errorf("the earlier report %s: %w", path, err)
		}
		return snap, fmt.Sprintf("%s, as the report of %s read it", earlier.Run.Database, earlier.Run.GeneratedAt.UTC().Format(time.RFC3339)), nil
	}
}

// snapshotFromReport is our side as an earlier report recorded it: the artists
// it covered, their albums, and all our labels. The report names no artist it
// did not cover, so a label with the name of only such an artist is not
// listed as an artist's own name.
func snapshotFromReport(earlier labelreport.Report) (*snapshot, error) {
	if len(earlier.Artists) == 0 || len(earlier.AlbumDetail) == 0 {
		return nil, errors.New("it holds no artists or no albums")
	}
	snap := &snapshot{
		Artists: earlier.Artists,
		// A report from before --order existed names none; it went by id.
		Order:                        labelreport.OrderByID,
		Albums:                       map[uint]*labelreport.Album{},
		AlbumsByArtist:               map[uint][]uint{},
		ReleaseGroups:                map[string]bool{},
		Labels:                       slices.Clone(earlier.LabelsHere.Unmatched),
		AlbumsWithoutBrowsableArtist: earlier.Run.AlbumsWithoutBrowsableArtist,
		ArtistsLeftOut:               earlier.Run.ArtistsWithMBID - len(earlier.Artists),

		ArtistsWithUpcomingShow:        earlier.Run.ArtistsWithUpcomingShow,
		CoveredArtistsWithUpcomingShow: earlier.Run.CoveredArtistsWithUpcomingShow,
	}
	if earlier.Run.ArtistOrder != "" {
		snap.Order = earlier.Run.ArtistOrder
	}
	if at := earlier.Run.NextShowRankedAt; at != nil {
		snap.RankedAt = *at
	}
	for _, m := range earlier.LabelsHere.Matches {
		snap.Labels = append(snap.Labels, m.Here)
	}
	for _, detail := range earlier.AlbumDetail {
		album := detail.Album
		snap.Albums[album.ReleaseID] = &album
		snap.ReleaseGroups[album.ReleaseGroupID] = true
		for _, id := range album.ArtistIDs {
			snap.AlbumsByArtist[id] = append(snap.AlbumsByArtist[id], album.ReleaseID)
		}
	}
	return snap, nil
}

// runDumpReport writes the report from an unpacked MusicBrainz download. It
// builds no MusicBrainz client and sends nothing.
//
// The definitions are those of a run against MusicBrainz: an album's pressings
// are the ones crediting a covered artist, or, when there is none, all of its
// release group's. It differs in this: pressings carry no country and no date,
// no artist is too long to read whole, and an artist or release group whose id
// the download lacks counts as a failed browse, as MusicBrainz's "not found"
// does, but does not fail the run, since a rerun would find the same.
func runDumpReport(ctx context.Context, load snapshotSource, opts options, w io.Writer) error {
	start := time.Now()
	if err := checkOutPath(opts.outPath); err != nil {
		return err
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return err
	}
	snap, target, err := load()
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "Artists with a MusicBrainz id credited on an album: %d; their albums: %d (MusicBrainz download: %s, exported %s)\n\n",
		len(snap.Artists), len(snap.Albums), opts.dumpDir, dump.ExportedAt.UTC().Format(time.RFC3339))

	// Only what this run covers is asked for, so the merged ids counted are its.
	var artists, groups []string
	for _, a := range snap.firstArtists(opts.limit) {
		artists = append(artists, a.MBID)
		for _, id := range snap.AlbumsByArtist[a.ID] {
			groups = append(groups, snap.Albums[id].ReleaseGroupID)
		}
	}
	pressings, err := dump.LoadAlbumPressings(ctx, groups, artists)
	if err != nil {
		return err
	}
	in := collectFromDump(snap, opts.limit, pressings, w)
	in.Run.Database = target
	in.Run.MusicBrainzAPI = "not asked; a MusicBrainz download was read"
	in.Run.Download = &labelreport.Download{
		Directory: opts.dumpDir, ExportedAt: dump.ExportedAt.UTC(),
		MergedArtistIDs: pressings.MergedArtists(), MergedReleaseGroupIDs: pressings.MergedReleaseGroups(),
	}
	for _, t := range pressings.Rows {
		in.Run.Download.Rows = append(in.Run.Download.Rows, labelreport.NamedCount{Name: t.Table, Count: t.Rows})
	}
	_, err = publish(in, start, opts.outPath, w)
	return err
}

// collectFromDump is collect over a download.
func collectFromDump(snap *snapshot, limit int, pressings *mbdump.AlbumPressings, progress io.Writer) labelreport.Input {
	c := newCollector(snap, limit, progress)
	return c.collectFrom(source{
		artist: func(_, _ int, artist labelreport.Artist) bool {
			if !pipeline.IsValidMBID(artist.MBID) {
				c.run.ArtistsBadMBID = append(c.run.ArtistsBadMBID, artist.ID)
				return true
			}
			ps, err := pressings.OfArtist(artist.MBID)
			if err != nil {
				c.run.ArtistsFailed = append(c.run.ArtistsFailed, labelreport.ArtistFailure{ArtistID: artist.ID, Error: err.Error()})
				_, _ = fmt.Fprintf(progress, "artist %d: %v\n", artist.ID, err)
				return true
			}
			c.run.ArtistsDone++
			c.browsedWhole[artist.ID] = true
			for _, p := range ps {
				for _, releaseGroup := range p.ReleaseGroups {
					c.addFound(releaseGroup, dumpPressing(p))
				}
			}
			return true
		},
		releaseGroup: func(album labelreport.Album) labelreport.AlbumLookup {
			lookup := labelreport.AlbumLookup{Lookup: labelreport.LookupAlbumBrowse, Pressings: []labelreport.Pressing{}}
			ps, err := pressings.OfReleaseGroup(album.ReleaseGroupID)
			if err != nil {
				c.run.AlbumBrowsesFailed++
				_, _ = fmt.Fprintf(progress, "album %d: %v\n", album.ReleaseID, err)
				lookup.Lookup = labelreport.LookupFailed
				return lookup
			}
			c.run.AlbumBrowsesDone++
			for _, p := range ps {
				lookup.Pressings = append(lookup.Pressings, dumpPressing(p))
			}
			return lookup
		},
	})
}

// dumpPressing is toPressing for a pressing of a download.
func dumpPressing(from *mbdump.Pressing) labelreport.Pressing {
	p := labelreport.Pressing{
		ReleaseID: from.MBID, Title: from.Title, Status: from.Status,
		Labels: []labelreport.PressingLabel{}, Credits: []labelreport.Credit{},
	}
	for _, l := range from.Labels {
		if l.MBID == "" {
			p.EntriesWithoutLabel++
			continue
		}
		p.Labels = append(p.Labels, labelreport.PressingLabel{
			LabelID: l.MBID, Name: l.Name, Type: l.Type, Disambiguation: l.Disambiguation, CatalogNumber: l.CatalogNumber,
		})
	}
	for _, a := range from.Credits {
		p.Credits = append(p.Credits, labelreport.Credit{Name: a.CreditedAs, ArtistID: a.MBID, ArtistName: a.Name})
	}
	return p
}
