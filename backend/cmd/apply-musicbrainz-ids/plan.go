package main

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-ids/proposals"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// change is one write: the artist's MusicBrainz id goes from Before, exactly as
// stored, to After.
type change struct {
	ArtistID uint    `json:"artist_id"`
	Name     string  `json:"name"`
	Before   *string `json:"before"`
	After    *string `json:"after"`
}

// skip is an artist the source names that is left as it is.
type skip struct {
	ArtistID uint
	Name     string
	MBID     string
	Reason   string
}

// match is an artist of ours and the MusicBrainz id to save for it.
type match struct {
	ArtistID uint
	Name     string
	MBID     string
}

// plan is everything a confirmed run writes, and what it leaves out.
type plan struct {
	Kind    string
	Changes []change
	Skips   []skip
	// Reviews has what a reviewed list says about each of its artists, by artist
	// id. The digest covers it, so the reasons confirmed are the ones that were read.
	Reviews map[uint]review `json:",omitempty"`
}

// mbid is the id a change is about: the one saved, or the one cleared.
func (p plan) mbid(c change) string {
	if p.Kind == mbtool.KindUndo {
		return *c.Before
	}
	return *c.After
}

func (p plan) PlanKind() string      { return p.Kind }
func (p plan) PlanChanges() []change { return p.Changes }

func (p plan) Digest(target string) (string, error) {
	return mbtool.DigestOf(fmt.Sprintf("%s%d-skip%d", p.Kind, len(p.Changes), len(p.Skips)), target, p)
}

// mayBeSaved is the owner's rule: tiers 1 and 2, with nothing against them.
func mayBeSaved(e proposals.Entry) bool {
	return (e.Tier == proposals.TierLink || e.Tier == proposals.TierFact) && len(e.Proposed.Against) == 0
}

// storedArtist is an artist as the database has it now.
type storedArtist struct {
	ID   uint
	Name string
	MBID *string `gorm:"column:musicbrainz_artist_id"`
}

func (a storedArtist) idKey() string {
	if a.MBID == nil {
		return ""
	}
	return mbdump.IDKey(*a.MBID)
}

// stored is what a plan is checked against.
type stored struct {
	byID map[uint]storedArtist
	// holding lists, by id in compared form, the artists that have it, the
	// lowest artist id first.
	holding map[string][]storedArtist
}

// loadStored reads the artists named and every artist that has an id.
func loadStored(tx *gorm.DB, artistIDs []uint) (stored, error) {
	var rows []storedArtist
	if err := tx.Raw(`SELECT id, name, musicbrainz_artist_id FROM artists WHERE id IN ? OR musicbrainz_artist_id IS NOT NULL ORDER BY id`, artistIDs).
		Scan(&rows).Error; err != nil {
		return stored{}, fmt.Errorf("reading artists: %w", err)
	}
	s := stored{byID: map[uint]storedArtist{}, holding: map[string][]storedArtist{}}
	for _, a := range rows {
		s.byID[a.ID] = a
		if key := a.idKey(); key != "" {
			s.holding[key] = append(s.holding[key], a)
		}
	}
	return s, nil
}

// planSave plans one save per match, or a skip that says why not. merged gives
// the old ids of each new one.
func planSave(matches []match, merged map[string][]string, now stored) plan {
	p := plan{Kind: mbtool.KindSave}
	for _, m := range matches {
		if reason := whyNotSaved(m, merged[m.MBID], now); reason != "" {
			p.Skips = append(p.Skips, skip{ArtistID: m.ArtistID, Name: m.Name, MBID: m.MBID, Reason: reason})
			continue
		}
		p.Changes = append(p.Changes, change{ArtistID: m.ArtistID, Name: m.Name, Before: now.byID[m.ArtistID].MBID, After: &m.MBID})
	}
	return p
}

func whyNotSaved(m match, mergedIDs []string, now stored) string {
	artist, exists := now.byID[m.ArtistID]
	switch {
	case !exists:
		return "the artist no longer exists"
	case artist.Name != m.Name:
		return fmt.Sprintf("the artist is now named %q", artist.Name)
	case artist.idKey() == m.MBID:
		return "the artist already has this id"
	case artist.idKey() != "":
		return fmt.Sprintf("the artist already has another id, %q", *artist.MBID)
	}
	if held := now.holding[m.MBID]; len(held) > 0 {
		return fmt.Sprintf("artist %d, %q, has this id", held[0].ID, held[0].Name)
	}
	for _, old := range mergedIDs {
		if held := now.holding[old]; len(held) > 0 {
			return fmt.Sprintf("artist %d, %q, has %s, an old id of the same MusicBrainz artist", held[0].ID, held[0].Name, old)
		}
	}
	return ""
}

// planUndo plans to put back what each saved change replaced, where the artist
// still has exactly the id that was saved.
func planUndo(saved []change, now stored) plan {
	p := plan{Kind: mbtool.KindUndo}
	for _, c := range saved {
		artist, exists := now.byID[c.ArtistID]
		reason := ""
		switch {
		case !exists:
			reason = "the artist no longer exists"
			if held := now.holding[*c.After]; len(held) > 0 {
				reason += fmt.Sprintf("; artist %d, %q, has the id now and keeps it", held[0].ID, held[0].Name)
			}
		case artist.MBID == nil:
			reason = "the artist has no id now"
		case *artist.MBID != *c.After:
			reason = fmt.Sprintf("the id was changed since, to %q", *artist.MBID)
		}
		if reason != "" {
			p.Skips = append(p.Skips, skip{ArtistID: c.ArtistID, Name: c.Name, MBID: *c.After, Reason: reason})
			continue
		}
		p.Changes = append(p.Changes, change{ArtistID: c.ArtistID, Name: artist.Name, Before: c.After, After: c.Before})
	}
	return p
}

// Write makes exactly the plan's changes, or returns an error for the caller to
// roll back on.
//
// updated_at stays: no page shows the id, and that column is the sitemap's
// lastmod, so moving it would announce hundreds of unchanged pages to search
// engines.
func (p plan) Write(tx *gorm.DB) error {
	doc, err := json.Marshal(p.Changes)
	if err != nil {
		return err
	}
	res := tx.Exec(`
UPDATE artists a SET musicbrainz_artist_id = v."after"
FROM jsonb_to_recordset(CAST(? AS jsonb)) AS v(artist_id bigint, "before" text, "after" text)
WHERE a.id = v.artist_id AND a.musicbrainz_artist_id IS NOT DISTINCT FROM v."before"`, string(doc))
	if res.Error != nil {
		return fmt.Errorf("writing the ids: %w", res.Error)
	}
	if res.RowsAffected != int64(len(p.Changes)) {
		return fmt.Errorf("writing the ids: %d artists changed, the plan has %d", res.RowsAffected, len(p.Changes))
	}
	return nil
}

// plays counts the radio plays that carry the id of one change, by what the
// radio matcher does with them once the artist has it.
type plays struct {
	ArtistID uint
	// Linked are already linked to the artist.
	Linked int
	// Waiting have no artist, and the next scheduled rematch tries them. The
	// matcher does not equate letter case, so it misses an id in capitals.
	Waiting int
	// SetAside have no artist after an earlier try. The scheduled rematch tries
	// them again only when a play of the same credit is still waiting.
	SetAside int
	// Elsewhere are linked to another artist. The scheduled rematch leaves
	// them, but one by label name matches a play's artist anew too, so it can
	// move them to this one.
	Elsewhere int
}

func (p plan) loadPlays(tx *gorm.DB) (map[uint]plays, error) {
	type wanted struct {
		ArtistID uint   `json:"artist_id"`
		MBID     string `json:"mbid"`
	}
	list := make([]wanted, len(p.Changes))
	for i, c := range p.Changes {
		list[i] = wanted{c.ArtistID, mbdump.IDKey(p.mbid(c))}
	}
	doc, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	var rows []plays
	if err := tx.Raw(`
SELECT v.artist_id,
       count(*) FILTER (WHERE p.artist_id = v.artist_id) AS linked,
       count(*) FILTER (WHERE p.artist_id IS NULL AND p.match_state = @unmatched) AS waiting,
       count(*) FILTER (WHERE p.artist_id IS NULL AND p.match_state <> @unmatched) AS set_aside,
       count(*) FILTER (WHERE p.artist_id <> v.artist_id) AS elsewhere
FROM jsonb_to_recordset(CAST(@wanted AS jsonb)) AS v(artist_id bigint, mbid text)
JOIN radio_plays p ON lower(btrim(p.musicbrainz_artist_id)) = v.mbid
GROUP BY v.artist_id`, map[string]any{"unmatched": catalogm.RadioPlayMatchStateUnmatched, "wanted": string(doc)}).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("counting radio plays: %w", err)
	}
	byArtist := map[uint]plays{}
	for _, r := range rows {
		byArtist[r.ArtistID] = r
	}
	return byArtist, nil
}
