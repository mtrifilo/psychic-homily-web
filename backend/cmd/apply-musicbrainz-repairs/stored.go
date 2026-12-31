package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// values are columns of one artist, with nil for NULL.
type values map[string]*string

// The columns of an artist that this command can write, by field.
const (
	idField     = "MusicBrainz id"
	placeField  = "place"
	playerField = "album player"
	marksField  = "import marks"
	photoField  = "photo"
)

var (
	placeParts   = []string{"city", "state", "country"}
	columnsByOdd = map[string][]string{
		idField: {"musicbrainz_artist_id"},
		// The metro follows from the other three.
		placeField:  {"city", "state", "country", "metro"},
		playerField: {"bandcamp_embed_url", "bandcamp_embed_source"},
		// Only jobs that look an artist up by its stored id write these two.
		marksField: {"discography_synced_at", "links_enrich_attempted_at"},
		photoField: {"image_url", "image_source", "image_source_url", "image_license", "image_author"},
	}
	allFields = slices.Concat([]string{idField}, fills.LinkFields, []string{placeField, playerField, marksField, photoField})
)

// columnsOf gives the columns of a field, or nil for one that does not exist.
func columnsOf(field string) []string {
	if slices.Contains(fills.LinkFields, field) {
		return []string{field}
	}
	return columnsByOdd[field]
}

var writtenColumns = func() []string {
	var all []string
	for _, field := range allFields {
		all = append(all, columnsOf(field)...)
	}
	return all
}()

// storedArtist is an artist as the database has it now.
type storedArtist struct {
	ID   uint
	Name string
	// all has every column this command can write, exactly as stored.
	all values
}

func (a *storedArtist) mbid() string { return mbdump.IDKey(trimmed(a.all["musicbrainz_artist_id"])) }

// columns gives the columns of a field, exactly as stored.
func (a *storedArtist) columns(field string) values { return a.all.of(field) }

func trimmed(s *string) string { return strings.TrimSpace(shared.DerefOrEmpty(s)) }

// artists is every artist, since any of them can hold a link of the plan. Only the
// removals, which write no link and no id, load no more than the listed ones: there
// holdingPage and holdingID say nothing.
type artists struct {
	byID map[uint]*storedArtist
	// holdingPage lists, by account, the artists with a link to it, the lowest id
	// first.
	holdingPage map[mbtool.Account][]*storedArtist
	// holdingID lists by MusicBrainz id the artists that have it.
	holdingID map[string][]uint
}

func loadArtists(tx *gorm.DB) (artists, error) { return loadArtistsWhere(tx, "true") }

func loadArtistsWhere(tx *gorm.DB, where string, args ...any) (artists, error) {
	var pairs []string
	for _, column := range writtenColumns {
		pairs = append(pairs, fmt.Sprintf("'%[1]s', %[1]s", column))
	}
	var rows []struct {
		ID         uint
		Name, Cols string
	}
	if err := tx.Raw(`SELECT id, name, jsonb_build_object(`+strings.Join(pairs, ", ")+`)::text AS cols FROM artists WHERE `+where+` ORDER BY id`, args...).Scan(&rows).Error; err != nil {
		return artists{}, fmt.Errorf("reading artists: %w", err)
	}
	out := artists{byID: make(map[uint]*storedArtist, len(rows)), holdingPage: map[mbtool.Account][]*storedArtist{}, holdingID: map[string][]uint{}}
	for _, r := range rows {
		a := &storedArtist{ID: r.ID, Name: r.Name}
		if err := json.Unmarshal([]byte(r.Cols), &a.all); err != nil {
			return artists{}, fmt.Errorf("reading artist %d: %w", r.ID, err)
		}
		out.byID[a.ID] = a
		if id := a.mbid(); id != "" {
			out.holdingID[id] = append(out.holdingID[id], a.ID)
		}
		for _, link := range mbtool.LinkColumns(catalogm.Social{Website: a.all["website"], Bandcamp: a.all["bandcamp"], Spotify: a.all["spotify"], Instagram: a.all["instagram"],
			Facebook: a.all["facebook"], Twitter: a.all["twitter"], YouTube: a.all["youtube"], SoundCloud: a.all["soundcloud"]}) {
			if page, ok := pageOf(link.URL); ok {
				out.holdingPage[page] = append(out.holdingPage[page], a)
			}
		}
	}
	return out, nil
}

// othersHolding lists the artists besides this one with a link to the page that
// the value of a link field leads to.
func (a artists) othersHolding(field string, link *string, artistID uint) []uint {
	page, ok := pageOfStored(field, link)
	if !ok {
		return nil
	}
	var others []uint
	for _, other := range a.holdingPage[page] {
		if other.ID != artistID && !slices.Contains(others, other.ID) {
			others = append(others, other.ID)
		}
	}
	return others
}

// pageOfStored is pageOf for the value of a link field, which can be a bare handle.
func pageOfStored(field string, value *string) (mbtool.Account, bool) {
	link, ok := utils.ResolveStoredSocialValue(field, trimmed(value))
	if !ok {
		return mbtool.Account{}, false
	}
	return pageOf(link)
}

// othersWithID lists the artists besides this one that have a MusicBrainz id.
func (a artists) othersWithID(mbid string, artistID uint) []uint {
	return slices.DeleteFunc(slices.Clone(a.holdingID[mbid]), func(id uint) bool { return id == artistID })
}

// copiedTable is a table with rows that go when a release goes. key is the
// column that holds the release's id, and where narrows the rows to releases.
type copiedTable struct{ name, key, where string }

// copiedTables are in the order in which the rows can come back. A foreign key
// removes the rows of those between the releases and the queue, and Write those
// from the queue on.
var copiedTables = []copiedTable{
	{"releases", "id", "true"},
	{"artist_releases", "release_id", "true"},
	{"release_labels", "release_id", "true"},
	{"release_label_assertions", "release_id", "true"},
	{"release_external_links", "release_id", "true"},
	{"artist_release_alert_batch", "release_id", "true"},
	{"label_release_alert_batch", "release_id", "true"},
	{imageQueue, "entity_id", "entity_type = 'release'"},
	{tagTable, "entity_id", "entity_type = 'release'"},
	{voteTable, "entity_id", "entity_type = 'release'"},
}

// These hold the tags of every kind of entity, and what people think of them.
const (
	tagTable  = "entity_tags"
	voteTable = "tag_votes"
)

// imageQueue holds the jobs that look for a cover. Of the tables that name a
// release without a foreign key it is the only one that no person writes to, so
// the only one that never keeps a release from being deleted.
const imageQueue = "image_enrich_queue"

// playLink is a radio play that was linked to a release. The matcher chose the
// release for the play's artist.
type playLink struct {
	ID       uint    `json:"id"`
	ArtistID *uint   `json:"artist_id"`
	Source   *string `json:"release_link_source"`
}

// rowsByTable are full copies of rows.
type rowsByTable map[string][]json.RawMessage

// releaseCopy is all that is needed to put a deleted release back.
type releaseCopy struct {
	ID    uint        `json:"id"`
	Title string      `json:"title"`
	Rows  rowsByTable `json:"rows"`
	Plays []playLink  `json:"plays"`
	// Lifted are the traces of a person that did not keep the release, since the
	// list says that it was reviewed.
	Lifted []trace `json:"lifted,omitempty"`
}

// namedBy gives the table that a column of a copied row names, besides releases and
// artists.
var namedBy = map[string]string{"label_id": "labels", "tag_id": "tags", "user_id": "users", "added_by_user_id": "users", "asserted_by_user_id": "users"}

// names gives by table the ids of the rows that the copy names.
func (r releaseCopy) names() map[string][]uint {
	ids := map[string][]uint{}
	for _, table := range mbtool.SortedKeys(r.Rows) {
		for _, row := range r.Rows[table] {
			var of map[string]any
			_ = json.Unmarshal(row, &of)
			for _, column := range mbtool.SortedKeys(namedBy) {
				table := namedBy[column]
				if id, ok := of[column].(float64); ok && !slices.Contains(ids[table], uint(id)) {
					ids[table] = append(ids[table], uint(id))
				}
			}
		}
	}
	return ids
}

// addresses are what a visitor can open from the release: its links and its cover.
func (r releaseCopy) addresses() []string {
	found := []string{}
	for _, table := range []string{"release_external_links", "releases"} {
		for _, row := range r.Rows[table] {
			var of struct {
				URL   string `json:"url"`
				Cover string `json:"cover_art_url"`
			}
			_ = json.Unmarshal(row, &of)
			if address := cmp.Or(of.URL, of.Cover); address != "" {
				found = append(found, address)
			}
		}
	}
	return found
}

func anyHasAddress(releases []releaseCopy, address *string) bool {
	return slices.ContainsFunc(releases, func(r releaseCopy) bool {
		return slices.ContainsFunc(r.addresses(), func(a string) bool { return strings.TrimSpace(a) == trimmed(address) })
	})
}

// check refuses a copy that is not the one release, with rows that are its own.
func (r releaseCopy) check(artistID uint) error {
	for _, t := range copiedTables {
		for _, row := range r.Rows[t.name] {
			var of map[string]any
			if err := json.Unmarshal(row, &of); err != nil {
				return err
			}
			if of[t.key] != float64(r.ID) || t.key == "entity_id" && of["entity_type"] != "release" || t.name == "artist_releases" && of["artist_id"] != float64(artistID) || t.name == "releases" && of["title"] != r.Title {
				return fmt.Errorf("a row of %s belongs to another release or artist, or has another title", t.name)
			}
		}
	}
	if len(r.Rows["releases"]) != 1 {
		return errors.New("its own row is not there once")
	}
	return r.Rows.checkTables(copiedTableNames())
}

func (rows rowsByTable) checkTables(known []string) error {
	for _, table := range mbtool.SortedKeys(rows) {
		if !slices.Contains(known, table) {
			return fmt.Errorf("it has rows of %s", table)
		}
	}
	return nil
}

// storedRelease is a listed release as the database has it now.
type storedRelease struct {
	releaseCopy
	// credited are the artists on it, and links the addresses it can be heard at.
	credited []uint
	links    []string
	// traces are what a person did with it.
	traces []trace
}

// memberLink is a computed link between two artists, such as a band and a member.
type memberLink struct {
	Source uint        `json:"source_artist_id"`
	Target uint        `json:"target_artist_id"`
	Type   string      `json:"relationship_type"`
	Rows   rowsByTable `json:"rows"`
}

// check refuses a copy with rows of another link than the one it names, which is
// what the dry run prints.
func (m memberLink) check(artistID uint) error {
	if m.Source != artistID && m.Target != artistID || !slices.Contains(memberTypes, m.Type) {
		return errors.New("it is no link of the artist to a bandmate")
	}
	for _, table := range memberTables {
		if len(m.Rows[table]) != 1 {
			return fmt.Errorf("its row of %s is not there once", table)
		}
		var of struct {
			Source uint   `json:"source_artist_id"`
			Target uint   `json:"target_artist_id"`
			Type   string `json:"relationship_type"`
			SaidBy string `json:"source"`
		}
		if err := json.Unmarshal(m.Rows[table][0], &of); err != nil {
			return err
		}
		if of.Source != m.Source || of.Target != m.Target || of.Type != m.Type || table == memberTables[1] && of.SaidBy != catalogm.ConnectionFactSourceMusicBrainz {
			return fmt.Errorf("its row of %s is about another link", table)
		}
	}
	return m.Rows.checkTables(memberTables)
}

// stored is what a plan of repairs is checked against.
type stored struct {
	artists
	releases map[uint]*storedRelease
	// members lists by artist the links that a MusicBrainz pass alone computed.
	members map[uint][]memberLink
	// releaseLinks has by artist and release the addresses of its releases.
	releaseLinks map[uint]map[uint][]string
	// nextPlayers has by artist the album player that follows from its releases
	// without any listed one, where one does. It is read only to clear players.
	nextPlayers map[uint]string
}

// refuseUnknownTables stops when rows would go with those of a table and are not
// among the copied ones. Only the table that stays may refer to it another way.
func refuseUnknownTables(tx *gorm.DB, root string, copied []string, stays string) error {
	var rows []struct{ Name, Action string }
	if err := tx.Raw(`
WITH RECURSIVE gone AS (
	SELECT CAST(@root AS regclass)::oid AS id
	UNION
	SELECT c.conrelid FROM pg_constraint c JOIN gone ON gone.id = c.confrelid WHERE c.contype = 'f' AND c.confdeltype = 'c'
)
SELECT DISTINCT c.conrelid::regclass::text AS name, c.confdeltype::text AS action
FROM pg_constraint c JOIN gone ON gone.id = c.confrelid WHERE c.contype = 'f'`, map[string]any{"root": root}).Scan(&rows).Error; err != nil {
		return fmt.Errorf("reading what refers to %s: %w", root, err)
	}
	for _, r := range rows {
		if r.Name != stays && (r.Action != "c" || !slices.Contains(copied, r.Name)) {
			return fmt.Errorf("the table %s refers to %s, and this command does not copy its rows", r.Name, root)
		}
	}
	return nil
}

func refuseUnknownReleaseTables(tx *gorm.DB) error {
	return refuseUnknownTables(tx, "releases", copiedTableNames(), "radio_plays")
}

func copiedTableNames() []string {
	var names []string
	for _, t := range copiedTables {
		names = append(names, t.name)
	}
	return names
}

// lockStored keeps the listed releases, what hangs from them, the plays linked to
// them and the computed links of the artists as they are until the transaction
// ends. A row that would refer to one of those waits too; nothing that only reads
// does.
func lockStored(tx *gorm.DB, artistIDs, releaseIDs []uint) error {
	// The releases first and alone: a row that refers to one can still be committed
	// while this waits, and only a later statement sees it.
	if len(releaseIDs) > 0 {
		if err := tx.Exec(`SELECT 1 FROM releases WHERE id IN ? ORDER BY id FOR UPDATE`, releaseIDs).Error; err != nil {
			return fmt.Errorf("locking the releases: %w", err)
		}
		if err := lockTags(tx, `id IN (SELECT tag_id FROM entity_tags WHERE entity_type = 'release' AND entity_id IN ?)`, releaseIDs); err != nil {
			return err
		}
	}
	locks := []string{`SELECT 1 FROM artist_relationships WHERE relationship_type IN @types AND (source_artist_id IN @artists OR target_artist_id IN @artists) ORDER BY ` + memberKey}
	if len(releaseIDs) > 0 {
		for _, t := range append(slices.Clone(copiedTables[1:]), copiedTable{"radio_plays", "release_id", "true"}) {
			locks = append(locks, fmt.Sprintf(`SELECT 1 FROM %[1]s WHERE %[2]s AND %[3]s IN @releases ORDER BY %[3]s`, t.name, t.where, t.key))
		}
	}
	for i, lock := range locks {
		locks[i] = fmt.Sprintf(`SELECT count(*) FROM (%s FOR UPDATE) t`, lock)
	}
	if err := tx.Exec(strings.Join(locks, ` UNION ALL `), map[string]any{"types": memberTypes, "artists": artistIDs, "releases": releaseIDs}).Error; err != nil {
		return fmt.Errorf("locking what hangs from the releases and the links between artists: %w", err)
	}
	return nil
}

// lockTags takes the tags whose usage count will change, before the artists and
// before any row that names a tag: the API's deletions, a merge of tags and a
// removed tag take them in that order, and the opposite one could deadlock.
func lockTags(tx *gorm.DB, where string, ids []uint) error {
	if err := tx.Exec(`SELECT 1 FROM tags WHERE `+where+` ORDER BY id FOR UPDATE`, ids).Error; err != nil {
		return fmt.Errorf("locking the tags: %w", err)
	}
	return nil
}

func idsOf(entries []entry) (artistIDs, releaseIDs []uint) {
	for _, e := range entries {
		artistIDs = append(artistIDs, e.ArtistID)
		releaseIDs = append(releaseIDs, e.Releases...)
	}
	return artistIDs, releaseIDs
}

func loadStored(tx *gorm.DB, entries []entry, clear []string) (stored, error) {
	if err := refuseUnknownReleaseTables(tx); err != nil {
		return stored{}, err
	}
	// A link with a vote is left alone, and a vote keeps its link from being deleted.
	if err := refuseUnknownTables(tx, memberTables[0], memberTables, "artist_relationship_votes"); err != nil {
		return stored{}, err
	}
	all, err := loadArtists(tx)
	if err != nil {
		return stored{}, err
	}
	s := stored{artists: all, members: map[uint][]memberLink{}}
	artistIDs, releaseIDs := idsOf(entries)
	if slices.Contains(clear, clearPlayers) {
		if s.nextPlayers, err = catalog.BandcampEmbedsWithoutReleases(tx, artistIDs, releaseIDs); err != nil {
			return stored{}, err
		}
	}
	if s.releases, err = loadReleases(tx, releaseIDs); err != nil {
		return stored{}, err
	}
	if err := s.loadMembers(tx, artistIDs); err != nil {
		return stored{}, err
	}
	if s.releaseLinks, err = loadReleaseLinks(tx, artistIDs); err != nil {
		return stored{}, err
	}
	return s, nil
}

// onRelease reports whether a release of the artist that is there has the address.
func (s storedForUndo) onRelease(artistID uint, address *string) bool {
	for _, links := range s.releaseLinks[artistID] {
		if slices.Contains(links, trimmed(address)) {
			return true
		}
	}
	return false
}

func loadReleaseLinks(tx *gorm.DB, artistIDs []uint) (map[uint]map[uint][]string, error) {
	var links []struct {
		ArtistID, ReleaseID uint
		URL                 string
	}
	if err := tx.Raw(`SELECT DISTINCT ar.artist_id, l.release_id, btrim(l.url) AS url
		FROM artist_releases ar JOIN release_external_links l ON l.release_id = ar.release_id WHERE ar.artist_id IN ?`, artistIDs).Scan(&links).Error; err != nil {
		return nil, fmt.Errorf("reading the links of the artists' releases: %w", err)
	}
	byArtist := map[uint]map[uint][]string{}
	for _, l := range links {
		if byArtist[l.ArtistID] == nil {
			byArtist[l.ArtistID] = map[uint][]string{}
		}
		byArtist[l.ArtistID][l.ReleaseID] = append(byArtist[l.ArtistID][l.ReleaseID], l.URL)
	}
	return byArtist, nil
}

func loadReleases(tx *gorm.DB, ids []uint) (map[uint]*storedRelease, error) {
	releases := map[uint]*storedRelease{}
	if len(ids) == 0 {
		return releases, nil
	}
	var copies []string
	for i, t := range copiedTables {
		copies = append(copies, fmt.Sprintf(`SELECT %d, t.%s, to_jsonb(t)::text FROM %s t WHERE %s AND t.%s IN @ids`, i, t.key, t.name, t.where, t.key))
	}
	var rows []struct {
		Position  int
		ReleaseID uint
		Copy      string
	}
	if err := tx.Raw(`SELECT * FROM (`+strings.Join(copies, ` UNION ALL `)+`) AS c("position", release_id, copy) ORDER BY 1, 2, 3`, map[string]any{"ids": ids}).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("copying the releases: %w", err)
	}
	for _, r := range rows {
		// The first table is the releases themselves.
		if r.Position == 0 {
			releases[r.ReleaseID] = &storedRelease{releaseCopy: releaseCopy{ID: r.ReleaseID, Rows: rowsByTable{}, Plays: []playLink{}}}
		}
		// A table without a foreign key can name a release that is gone.
		release, table := releases[r.ReleaseID], copiedTables[r.Position].name
		if release == nil {
			continue
		}
		release.Rows[table] = append(release.Rows[table], json.RawMessage(r.Copy))
		if err := release.read(table, r.Copy); err != nil {
			return nil, fmt.Errorf("reading release %d: %w", r.ReleaseID, err)
		}
	}
	var plays []struct {
		ID, ReleaseID uint
		ArtistID      *uint
		Source        *string
	}
	if err := tx.Raw(`SELECT id, artist_id, release_link_source AS source, release_id FROM radio_plays WHERE release_id IN ? ORDER BY id`, ids).Scan(&plays).Error; err != nil {
		return nil, fmt.Errorf("reading the plays of the releases: %w", err)
	}
	for _, p := range plays {
		releases[p.ReleaseID].Plays = append(releases[p.ReleaseID].Plays, playLink{ID: p.ID, ArtistID: p.ArtistID, Source: p.Source})
	}
	traces, err := loadTraces(tx, ids)
	if err != nil {
		return nil, err
	}
	for id, found := range traces {
		if releases[id] != nil {
			releases[id].traces = found
		}
	}
	return releases, nil
}

// read takes out of a copied row what a decision needs.
func (r *storedRelease) read(table, row string) error {
	var of struct {
		Title    string `json:"title"`
		ArtistID uint   `json:"artist_id"`
		URL      string `json:"url"`
	}
	if err := json.Unmarshal([]byte(row), &of); err != nil {
		return err
	}
	switch table {
	case "releases":
		r.Title = of.Title
	case "artist_releases":
		if !slices.Contains(r.credited, of.ArtistID) {
			r.credited = append(r.credited, of.ArtistID)
		}
	case "release_external_links":
		r.links = append(r.links, of.URL)
	}
	return nil
}

// trace is one kind of thing that a person did with a release.
type trace struct {
	Kind  string `json:"kind"`
	Times int    `json:"times"`
}

func (t trace) String() string {
	return fmt.Sprintf("%s (%d)", cmp.Or(traceMeaning[t.Kind], "named in "+t.Kind), t.Times)
}

func textOf(traces []trace) string {
	var texts []string
	for _, t := range traces {
		texts = append(texts, t.String())
	}
	return strings.Join(texts, ", ")
}

// whyStays says why a release is not deleted, or gives what the review lifted.
func (r *storedRelease) whyStays(artistID uint, reviewed bool) (lifted []trace, reason, detail string) {
	var holding []trace
	for _, t := range r.traces {
		if reviewed && slices.Contains(liftable, t.Kind) {
			lifted = append(lifted, t)
		} else {
			holding = append(holding, t)
		}
	}
	switch {
	case len(r.credited) != 1 || r.credited[0] != artistID:
		return nil, skipCredits, fmt.Sprintf("%q, artists %d", r.Title, r.credited)
	case len(holding) > 0:
		return nil, skipTouched, fmt.Sprintf("%q: %s", r.Title, textOf(holding))
	}
	return lifted, "", ""
}

// Rows of a table that names a release and that stand for something else than the
// others there.
const (
	importLog  = "audit_logs of the import"
	importTag  = "entity_tags of the import"
	importVote = "tag_votes of the import"
)

// importedBy is whoever imported the release that a row of the table names. Every
// signed-in visitor can tag and vote.
func importedBy(table string) string {
	return `(SELECT l.actor_id FROM audit_logs l WHERE l.action = 'create_release' AND l.entity_type = 'release' AND l.entity_id = ` + table + `.entity_id)`
}

// traceKinds tells such rows apart.
var traceKinds = map[string]string{
	"audit_logs": `CASE WHEN action = 'create_release' THEN '` + importLog + `' ELSE 'audit_logs' END`,
	tagTable:     `CASE WHEN added_by_user_id IN ` + importedBy(tagTable) + ` THEN '` + importTag + `' ELSE '` + tagTable + `' END`,
	// The API gives a tag that it makes on the way the vote of whoever set it.
	voteTable: `CASE WHEN user_id IN ` + importedBy(voteTable) + ` THEN '` + importVote + `' ELSE '` + voteTable + `' END`,
}

// liftable are the traces that an admin leaves who imports a release with its tags
// and its label. They keep a release unless a person has reviewed it. Any label
// counts, also one that another admin set: no visitor can set one.
var liftable = []string{"releases", importLog, importTag, importVote, "release_label_assertions", "label by hand"}

// traceMeaning says what a kind of trace stands for. A table that is missing here
// counts as a trace too, by its name.
var traceMeaning = map[string]string{
	"user_bookmarks": "saved by a visitor", "collection_items": "in a collection", "comments": "commented on",
	"comment_subscriptions": "comments followed", "comment_last_read": "comments read", "entity_tags": "tagged", "tag_votes": "tag voted on",
	"entity_reports": "reported", "revisions": "edited", "pending_entity_edits": "edit suggested", "entity_edit_audit_logs": "edit decided",
	"audit_logs": "in the admin log", "requests": "in a request", "entity_requests": "made from a request",
	"entity_former_slugs": "had another address", "notification_log": "in a notification", "source_configs": "read from a source of its own",
	importLog: "added by an admin", importTag: "tagged by that admin", importVote: "tag voted on by that admin",
	"release_label_assertions": "label set by a person", "label by hand": "put on a label by an admin", "radio_plays": "linked to a play by an admin", "releases": "added by a person",
}

// loadTraces finds by release what a person did with it. The tables without a
// foreign key come from the inventory that the release deletion of the API walks.
func loadTraces(tx *gorm.DB, ids []uint) (map[uint][]trace, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	const release = "release"
	parts := []string{
		`SELECT 'releases', id FROM releases WHERE id IN @ids AND data_source = @editor`,
		`SELECT 'release_label_assertions', release_id FROM release_label_assertions WHERE release_id IN @ids AND (source = @editor OR asserted_by_user_id IS NOT NULL)`,
		// This entry is about the label, and names the release only inside. Links of
		// a label made before assertions existed have no other sign of a person.
		`SELECT 'label by hand', id FROM releases r WHERE id IN @ids AND EXISTS (SELECT 1 FROM audit_logs l
			WHERE l.action = 'add_release_to_label' AND l.metadata ->> 'release_id' = r.id::text)`,
		`SELECT 'radio_plays', release_id FROM radio_plays WHERE release_id IN @ids AND release_link_source = @admin`,
	}
	for _, ref := range catalog.EntityRefColumns() {
		if ref.Table != imageQueue {
			kind := cmp.Or(traceKinds[ref.Table], `'`+ref.Table+`'`)
			parts = append(parts, fmt.Sprintf(`SELECT %[3]s, %[2]s FROM %[1]s WHERE entity_type IN @types AND %[2]s IN @ids`, ref.Table, ref.IDColumn, kind))
		}
	}
	var rows []struct {
		Name      string
		ReleaseID uint
		Times     int
	}
	if err := tx.Raw(`SELECT name, release_id, count(*) AS times FROM (`+strings.Join(parts, ` UNION ALL `)+`) AS t(name, release_id) GROUP BY 1, 2 ORDER BY 2, 1`, map[string]any{
		"ids": ids, "types": append([]string{release}, catalog.AlertTypesNamingEntity(release)...),
		"editor": catalogm.ConnectionFactSourceEditor, "admin": catalogm.RadioPlayReleaseLinkSourceAdmin,
	}).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading what people did with the releases: %w", err)
	}
	traces := map[uint][]trace{}
	for _, r := range rows {
		traces[r.ReleaseID] = append(traces[r.ReleaseID], trace{Kind: r.Name, Times: r.Times})
	}
	return traces, nil
}

// memberTables hold a computed link, in the order in which its rows can come back.
var memberTables = []string{"artist_relationships", "artist_relationship_assertions"}

// memberTypes are the links that follow from a band's members at MusicBrainz.
var memberTypes = []string{catalogm.RelationshipTypeMemberOf, catalogm.RelationshipTypeSideProject}

const memberKey = "source_artist_id, target_artist_id, relationship_type"

// loadMembers reads the links that a pass over the artists' MusicBrainz ids
// computed, that no other source gives and nobody voted on.
func (s *stored) loadMembers(tx *gorm.DB, artistIDs []uint) error {
	var rows []struct {
		Source, Target   uint
		Type, Link, Said string
	}
	if err := tx.Raw(`
SELECT r.source_artist_id AS source, r.target_artist_id AS target, r.relationship_type AS type, to_jsonb(r)::text AS link, to_jsonb(a)::text AS said
FROM artist_relationships r
JOIN artist_relationship_assertions a USING (`+memberKey+`)
WHERE r.relationship_type IN @types AND r.auto_derived AND (r.source_artist_id IN @ids OR r.target_artist_id IN @ids) AND a.source = @musicbrainz
	AND NOT EXISTS (SELECT 1 FROM artist_relationship_assertions o
		WHERE (o.source_artist_id, o.target_artist_id, o.relationship_type) = (r.source_artist_id, r.target_artist_id, r.relationship_type) AND o.source <> a.source)
	AND NOT EXISTS (SELECT 1 FROM artist_relationship_votes v
		WHERE (v.source_artist_id, v.target_artist_id, v.relationship_type) = (r.source_artist_id, r.target_artist_id, r.relationship_type))
ORDER BY 1, 2, 3`, map[string]any{"ids": artistIDs, "musicbrainz": catalogm.ConnectionFactSourceMusicBrainz,
		"types": memberTypes}).Scan(&rows).Error; err != nil {
		return fmt.Errorf("reading the computed links between artists: %w", err)
	}
	for _, r := range rows {
		link := memberLink{Source: r.Source, Target: r.Target, Type: r.Type,
			Rows: rowsByTable{memberTables[0]: {json.RawMessage(r.Link)}, memberTables[1]: {json.RawMessage(r.Said)}}}
		for _, id := range []uint{link.Source, link.Target} {
			s.members[id] = append(s.members[id], link)
		}
	}
	return nil
}

var errChanged = errors.New("something changed while this ran; make a new dry run")

// storedForUndo is what a record of repairs is checked against.
type storedForUndo struct {
	artists
	// exists has the recorded releases that are there, and taken by recorded
	// release another one that has its address, or had it since and is still
	// reached by it, or has its MusicBrainz id.
	exists map[uint]bool
	taken  map[uint]uint
	// named has by table the rows that the recorded ones name and that are there.
	named map[string]map[uint]bool
	// freePlays has by id the artist of each recorded play that has no release.
	freePlays map[uint]*uint
	// members has the keys of the recorded links between artists that are there.
	members map[string]bool
	// releaseLinks has by artist and release the links of the releases that are
	// there, for each artist that had a player from a recorded release.
	releaseLinks map[uint]map[uint][]string
	// live has by table the columns it has now.
	live map[string][]string
}

// fit gives copied rows as the database would hold them now. It leaves out the
// columns that a table has lost since, or names one that a row has a value for.
// Where a label, a tag or a person that a row names is gone since, gone lists it,
// and the row is as a deletion would have left it: without the person's name where
// the row is not a vote, and else not there. A tag that was merged into another
// counts as gone, since the record does not know the other.
func (s storedForUndo) fit(copied rowsByTable) (fitting rowsByTable, gone []string, lost string) {
	fitting = rowsByTable{}
	for _, table := range mbtool.SortedKeys(copied) {
		for _, row := range copied[table] {
			var of map[string]json.RawMessage
			_ = json.Unmarshal(row, &of)
			stays := true
			for _, column := range mbtool.SortedKeys(of) {
				var id uint
				named := namedBy[column]
				if named != "" && json.Unmarshal(of[column], &id) == nil && id != 0 && !s.named[named][id] {
					if what := fmt.Sprintf("%s %d", strings.TrimSuffix(named, "s"), id); !slices.Contains(gone, what) {
						gone = append(gone, what)
					}
					stays = stays && named == "users" && table != voteTable
					of[column] = json.RawMessage("null")
					row, _ = json.Marshal(of)
				}
				if slices.Contains(s.live[table], column) {
					continue
				}
				if string(of[column]) != "null" {
					return nil, nil, fmt.Sprintf("%s, column %q", table, column)
				}
				delete(of, column)
				row, _ = json.Marshal(of)
			}
			if stays {
				fitting[table] = append(fitting[table], row)
			}
		}
	}
	return fitting, gone, ""
}

func loadStoredForUndo(tx *gorm.DB, saved []change) (storedForUndo, error) {
	all, err := loadArtists(tx)
	if err != nil {
		return storedForUndo{}, err
	}
	s := storedForUndo{artists: all, exists: map[uint]bool{}, taken: map[uint]uint{}, named: map[string]map[uint]bool{}, freePlays: map[uint]*uint{}, members: map[string]bool{}, live: map[string][]string{}}
	rows := []json.RawMessage{}
	named := map[string][]uint{}
	var plays, sources, derived []uint
	for _, c := range saved {
		if len(c.Releases) > 0 && trimmed(c.Before["bandcamp_embed_source"]) == catalogm.BandcampEmbedSourceReleaseDerived {
			derived = append(derived, c.ArtistID)
		}
		for _, r := range c.Releases {
			rows = append(rows, r.Rows["releases"]...)
			for table, ids := range r.names() {
				named[table] = append(named[table], ids...)
			}
			for _, p := range r.Plays {
				plays = append(plays, p.ID)
			}
		}
		for _, m := range c.Members {
			sources = append(sources, m.Source)
		}
	}
	var columns []struct{ Name, Attname string }
	if err := tx.Raw(`SELECT c.relname AS name, a.attname FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		WHERE c.relname IN ? AND pg_table_is_visible(c.oid) AND a.attnum > 0 AND NOT a.attisdropped`, append(copiedTableNames(), memberTables...)).Scan(&columns).Error; err != nil {
		return storedForUndo{}, fmt.Errorf("reading the columns: %w", err)
	}
	for _, c := range columns {
		s.live[c.Name] = append(s.live[c.Name], c.Attname)
	}
	doc, err := json.Marshal(rows)
	if err != nil {
		return storedForUndo{}, err
	}
	var found []struct{ ID, Now uint }
	if err := tx.Raw(`SELECT v.id, r.id AS now FROM jsonb_populate_recordset(NULL::releases, CAST(? AS jsonb)) v
		JOIN releases r ON r.id = v.id OR r.slug = v.slug OR r.musicbrainz_release_group_id = v.musicbrainz_release_group_id
		UNION SELECT v.id, f.entity_id FROM jsonb_populate_recordset(NULL::releases, CAST(? AS jsonb)) v
		JOIN entity_former_slugs f ON f.entity_type = 'release' AND f.former_slug = v.slug AND f.entity_id <> v.id ORDER BY 1, 2`, string(doc), string(doc)).Scan(&found).Error; err != nil {
		return storedForUndo{}, fmt.Errorf("looking for the releases: %w", err)
	}
	for _, f := range found {
		if f.ID == f.Now {
			s.exists[f.ID] = true
		} else {
			s.taken[f.ID] = f.Now
		}
	}
	if len(named) > 0 {
		var parts []string
		ids := map[string]any{}
		for _, table := range mbtool.SortedKeys(named) {
			s.named[table] = map[uint]bool{}
			parts = append(parts, fmt.Sprintf(`SELECT '%[1]s' AS name, id FROM %[1]s WHERE id IN @%[1]s`, table))
			ids[table] = named[table]
		}
		var there []struct {
			Name string
			ID   uint
		}
		if err := tx.Raw(strings.Join(parts, ` UNION ALL `), ids).Scan(&there).Error; err != nil {
			return storedForUndo{}, fmt.Errorf("looking for the labels, tags and people: %w", err)
		}
		for _, r := range there {
			s.named[r.Name][r.ID] = true
		}
	}
	if len(derived) > 0 {
		if s.releaseLinks, err = loadReleaseLinks(tx, derived); err != nil {
			return storedForUndo{}, err
		}
	}
	if len(plays) > 0 {
		var free []struct {
			ID       uint
			ArtistID *uint
		}
		if err := tx.Raw(`SELECT id, artist_id FROM radio_plays WHERE id IN ? AND release_id IS NULL`, plays).Scan(&free).Error; err != nil {
			return storedForUndo{}, fmt.Errorf("looking for the plays: %w", err)
		}
		for _, p := range free {
			s.freePlays[p.ID] = p.ArtistID
		}
	}
	if len(sources) > 0 {
		var there []struct {
			Source, Target uint
			Type           string
		}
		if err := tx.Raw(`SELECT source_artist_id AS source, target_artist_id AS target, relationship_type AS type
			FROM artist_relationships WHERE source_artist_id IN ?`, sources).Scan(&there).Error; err != nil {
			return storedForUndo{}, fmt.Errorf("looking for the links between artists: %w", err)
		}
		for _, m := range there {
			s.members[memberLink{Source: m.Source, Target: m.Target, Type: m.Type}.key()] = true
		}
	}
	return s, nil
}
