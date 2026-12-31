package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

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
		if err := execOnAll(tx, plays, `
UPDATE radio_plays p SET release_id = NULL, release_link_source = NULL FROM `+playRows+`
WHERE p.id = v.id AND p.release_id = v.release_id`); err != nil {
			return fmt.Errorf("unlinking the plays: %w", err)
		}
	}
	if len(releaseIDs) > 0 {
		if err := expect(tx.Exec(`DELETE FROM `+imageQueue+` WHERE entity_type = 'release' AND entity_id IN ?`, releaseIDs), len(releases[imageQueue])); err != nil {
			return fmt.Errorf("deleting the waiting cover searches: %w", err)
		}
		if len(releases[tagTable]) > 0 {
			if err := catalog.AddTagUsage(tx, catalogm.TagEntityRelease, releaseIDs, -1); err != nil {
				return err
			}
		}
		for _, t := range copiedTables {
			if !t.lateLock || len(releases[t.name]) == 0 {
				continue
			}
			// Only the copied rows, so that a new one is still there to be found below.
			if err := execOnAll(tx, releases[t.name], fmt.Sprintf(`
DELETE FROM %[1]s t USING jsonb_populate_recordset(NULL::%[1]s, CAST(? AS jsonb)) v
WHERE t.entity_type = 'release' AND t.entity_id = v.entity_id AND to_jsonb(t) = to_jsonb(v)`, t.name)); err != nil {
				return fmt.Errorf("deleting the tags of the releases: %w", err)
			}
		}
		if err := expect(tx.Exec(`DELETE FROM releases WHERE id IN ?`, releaseIDs), len(releaseIDs)); err != nil {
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
					return fmt.Errorf("a person used release %d just now: %w", r.ID, errChanged)
				}
			}
		}
	}
	if links := members[memberTables[0]]; len(links) > 0 {
		// Its assertions go with a link.
		if err := execOnAll(tx, links, `
DELETE FROM artist_relationships r USING jsonb_populate_recordset(NULL::artist_relationships, CAST(? AS jsonb)) v
WHERE (r.source_artist_id, r.target_artist_id, r.relationship_type) = (v.source_artist_id, v.target_artist_id, v.relationship_type)`); err != nil {
			return fmt.Errorf("deleting the computed links between artists: %w", err)
		}
	}
	return nil
}

func (p plan) putBack(tx *gorm.DB, releases, members rowsByTable, plays []storedPlay) error {
	for _, t := range copiedTables {
		if err := insertCopies(tx, t.name, releases[t.name]); err != nil {
			return err
		}
	}
	if len(releases[tagTable]) > 0 {
		if err := catalog.AddTagUsage(tx, catalogm.TagEntityRelease, p.releaseIDs(), 1); err != nil {
			return err
		}
	}
	for _, table := range memberTables {
		if err := insertCopies(tx, table, members[table]); err != nil {
			return err
		}
	}
	if len(plays) == 0 {
		return nil
	}
	if err := execOnAll(tx, plays, `
UPDATE radio_plays p SET release_id = v.release_id, release_link_source = v.release_link_source FROM `+playRows+`
WHERE p.id = v.id AND p.release_id IS NULL AND p.artist_id IS NOT DISTINCT FROM v.artist_id`); err != nil {
		return fmt.Errorf("linking the plays again: %w", err)
	}
	return nil
}

// insertCopies puts rows back with every value they had, ids and times included.
// A column that the table got since takes its default.
func insertCopies(tx *gorm.DB, table string, copies []json.RawMessage) error {
	if len(copies) == 0 {
		return nil
	}
	var live []string
	if err := tx.Raw(`SELECT attname FROM pg_attribute WHERE attrelid = CAST(? AS regclass) AND attnum > 0 AND NOT attisdropped`, table).Scan(&live).Error; err != nil {
		return fmt.Errorf("reading the columns of %s: %w", table, err)
	}
	var columns []string
	for i, row := range copies {
		var of map[string]json.RawMessage
		if err := json.Unmarshal(row, &of); err != nil {
			return fmt.Errorf("a copied row of %s: %w", table, err)
		}
		// These names go into the statement as they are.
		names := mbtool.SortedKeys(of)
		for _, name := range names {
			if !slices.Contains(live, name) {
				return fmt.Errorf("%s has no column %q any more, and the record has values for it", table, name)
			}
		}
		if i > 0 && !slices.Equal(names, columns) {
			return fmt.Errorf("the copied rows of %s have different columns", table)
		}
		columns = names
	}
	list := `"` + strings.Join(columns, `", "`) + `"`
	if err := execOnAll(tx, copies, fmt.Sprintf(`INSERT INTO %[1]s (%[2]s) SELECT %[2]s FROM jsonb_populate_recordset(NULL::%[1]s, CAST(? AS jsonb))`, table, list)); err != nil {
		return fmt.Errorf("putting back the rows of %s: %w", table, err)
	}
	return nil
}

// execOnAll runs a statement over rows, given to it as one JSON document, and
// wants it to change as many.
func execOnAll[T any](tx *gorm.DB, rows []T, statement string) error {
	doc, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return expect(tx.Exec(statement, string(doc)), len(rows))
}

func expect(res *gorm.DB, want int) error {
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != int64(want) {
		return fmt.Errorf("%d rows changed, the plan has %d: %w", res.RowsAffected, want, errChanged)
	}
	return nil
}
