package main

import (
	"fmt"
	"slices"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

// Write makes exactly the plan's changes, or returns an error for the caller to
// roll back on.
func (p plan) Write(tx *gorm.DB) error {
	releases, members, plays := rowsByTable{}, rowsByTable{}, []storedPlay{}
	var artistRows []mbtool.ArtistRow
	for _, c := range p.Changes {
		for _, r := range c.Releases {
			releases.add(r.Rows)
			for _, play := range r.Plays {
				plays = append(plays, storedPlay{play, r.ID})
			}
		}
		for _, m := range c.Members {
			members.add(m.Rows)
		}
		if len(c.After) > 0 {
			artistRows = append(artistRows, mbtool.ArtistRow{ArtistID: c.ArtistID, Before: c.Before, After: c.After})
		}
	}
	var err error
	if p.Kind == mbtool.KindUndo {
		err = p.putBack(tx, releases, members, plays)
	} else {
		err = p.takeAway(tx, releases, members, plays)
	}
	if err != nil {
		return err
	}
	return mbtool.WriteArtists(tx, writtenColumns, artistRows)
}

// storedPlay is a play with the release it is linked to.
type storedPlay struct {
	playLink
	ReleaseID uint `json:"release_id"`
}

func (rows rowsByTable) add(more rowsByTable) {
	for table, copied := range more {
		rows[table] = append(rows[table], copied...)
	}
}

const playRows = `jsonb_to_recordset(CAST(? AS jsonb)) AS v(id bigint, artist_id bigint, release_id bigint, release_link_source text)`

// takeAway deletes releases as ReleaseService.DeleteRelease does, all at once,
// and the computed links between artists. The album player, which the API works out
// anew each time, is a column of the plan here.
func (p plan) takeAway(tx *gorm.DB, releases, members rowsByTable, plays []storedPlay) error {
	releaseIDs := p.releaseIDs()
	if len(plays) > 0 {
		// The foreign key would empty release_id alone, and the matcher writes a
		// source only with a release. artist_id and match_state are about the artist.
		if err := mbtool.ExecOnAll(tx, plays, `
UPDATE radio_plays p SET release_id = NULL, release_link_source = NULL FROM `+playRows+`
WHERE p.id = v.id AND p.release_id = v.release_id`); err != nil {
			return fmt.Errorf("unlinking the plays: %w", err)
		}
	}
	if len(releaseIDs) > 0 {
		if len(releases[tagTable]) > 0 {
			if err := catalog.AddTagUsage(tx, catalogm.TagEntityRelease, releaseIDs, -1); err != nil {
				return err
			}
		}
		for _, table := range []string{imageQueue, tagTable, voteTable} {
			// A new tag or vote is found below, a new search is not.
			if table != imageQueue && len(releases[table]) == 0 {
				continue
			}
			if err := mbtool.Expect(tx.Exec(`DELETE FROM `+table+` WHERE entity_type = 'release' AND entity_id IN ?`, releaseIDs), len(releases[table])); err != nil {
				return fmt.Errorf("deleting the rows of %s: %w", table, err)
			}
		}
		if err := mbtool.Expect(tx.Exec(`DELETE FROM releases WHERE id IN ?`, releaseIDs), len(releaseIDs)); err != nil {
			return fmt.Errorf("deleting the releases: %w", err)
		}
		// These tables have no foreign key, so the lock on the releases does not
		// keep a visitor from saving one while this runs. Of what a review lifted, only
		// the admin log stays.
		traces, err := loadTraces(tx, releaseIDs)
		if err != nil {
			return err
		}
		for _, c := range p.Changes {
			for _, r := range c.Releases {
				if slices.ContainsFunc(traces[r.ID], func(t trace) bool { return t.Kind != importLog || !slices.Contains(r.Lifted, t) }) {
					return fmt.Errorf("a person used release %d just now: %w", r.ID, mbtool.ErrChanged)
				}
			}
		}
	}
	if links := members[memberTables[0]]; len(links) > 0 {
		// Its assertions go with a link.
		if err := mbtool.ExecOnAll(tx, links, `
DELETE FROM artist_relationships r USING jsonb_populate_recordset(NULL::artist_relationships, CAST(? AS jsonb)) v
WHERE (r.source_artist_id, r.target_artist_id, r.relationship_type) = (v.source_artist_id, v.target_artist_id, v.relationship_type)`); err != nil {
			return fmt.Errorf("deleting the computed links between artists: %w", err)
		}
	}
	return nil
}

func (p plan) putBack(tx *gorm.DB, releases, members rowsByTable, plays []storedPlay) error {
	for _, t := range copiedTables {
		if err := mbtool.InsertCopies(tx, t.name, releases[t.name]); err != nil {
			return err
		}
	}
	if len(releases[tagTable]) > 0 {
		if err := catalog.AddTagUsage(tx, catalogm.TagEntityRelease, p.releaseIDs(), 1); err != nil {
			return err
		}
	}
	for _, table := range memberTables {
		if err := mbtool.InsertCopies(tx, table, members[table]); err != nil {
			return err
		}
	}
	if len(plays) == 0 {
		return nil
	}
	if err := mbtool.ExecOnAll(tx, plays, `
UPDATE radio_plays p SET release_id = v.release_id, release_link_source = v.release_link_source FROM `+playRows+`
WHERE p.id = v.id AND p.release_id IS NULL AND p.artist_id IS NOT DISTINCT FROM v.artist_id`); err != nil {
		return fmt.Errorf("linking the plays again: %w", err)
	}
	return nil
}
