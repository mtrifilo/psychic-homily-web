// Command apply-musicbrainz-fills saves the artist links and places that a
// reviewed report of propose-musicbrainz-fills proposes, or replaces a list of
// wrong ones, and can undo either.
//
// Usage:
//
//	# Dry run (default): prints what it would write, and the plan's digest.
//	# --list prints every value, and what is left out, by artist.
//	go run ./cmd/apply-musicbrainz-fills --env <file> --fills <report.json> --exclude <list.json> --dump <dir>
//	go run ./cmd/apply-musicbrainz-fills --env <file> --corrections <list.json>
//	go run ./cmd/apply-musicbrainz-fills --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// With --fills it saves every link and place the report proposes, except
//
//   - what --exclude names: a JSON list of {"artist_id", "name", "field",
//     "reason"}, where field is a link field, "place", or "*" for everything of
//     the artist. An entry for an artist that is not in the report, or for a field
//     without a proposal while others have one, is an error. The file is required,
//     so that a forgotten one is noticed; [] leaves nothing out;
//   - a place that rests on a person's birthplace alone, and one where the
//     artist began and that lies apart from its area.
//
// It fills empty fields only, a place only when city, state and country are all
// empty. It checks the report against the database again: an artist that is
// gone, renamed, has another MusicBrainz id or shares it with another of our
// artists gets nothing, and so does one whose links or country, as they are now,
// contradict MusicBrainz by the rules of the report. A link that another of our
// artists has by now is skipped, and so is a field that an edit once emptied:
// MusicBrainz may still have what an editor of ours took away. The buttons that
// clear a Spotify or Bandcamp link write no history, so a link removed with one
// comes back unless --exclude names it. --dump is the
// download the report was made from. The report must be as it was written: one with a
// verdict in its sample is refused.
//
// With --corrections, and only then, it replaces stored values: a JSON list of
// {"artist_id", "name", "field", "before", "after", "part"}, where field is a link
// field, "city", "state" or "country", before is null for an empty value, and part
// is a group to count by. A value is replaced only while the artist has that name
// and the value is still the one before. What is listed of one artist's place goes
// together or not at all, and what is not listed of it stays as it is stored now.
// Where a state is stored, a new country needs the state too, with the same value
// before and after if it stays. No value can be emptied. A link that another of our
// artists has is refused, also where the same list gives that artist another one:
// run the list again after that, and undo the later run first. Two artists cannot
// swap their links. No report and no download is read. An album player and a photo
// that came from the old link stay; the dry run names those artists.
//
// The undo puts back what was there, only where the value is still the one saved,
// and not a link that another of our artists has got since. It leaves what a job
// made from that value, such as a photo or a city.
//
// --confirm plans again with the artists table closed to other writers, and
// writes only when the digest equals --expect-plan, in one transaction. Reads go
// on. The changes go to --record before the commit; its last line says "applied"
// once the commit succeeded.
//
// It opens no connection but to the database. What an edit through the API does
// besides writing the columns:
//
//   - The metro that follows from the place is written here too, and updated_at
//     moves. So the sitemap gives these pages a new date, and a server with an
//     INDEXNOW_KEY sends their addresses to IndexNow within minutes.
//   - No page is refreshed. Artist and scene pages show the change once their
//     cached copy has expired, an hour at most, and a visit has made a new one.
//     IndexNow can announce a page before that.
//   - No revision and no audit entry is written: those belong to a user's edit.
//     The record file is the history.
//   - A new Bandcamp link makes the API ask Bandcamp for an album to play. This
//     does not, so an artist without a player gets the link and no player.
//
// What the server's own jobs do with the values:
//
//   - The weekly scene email lists bands of a scene that were added to the site
//     since a follower's last one. A place saved for a recent artist can put it
//     there; the dry run counts them.
//   - Only with ENABLE_IMAGE_ENRICH_SWEEP=1: the image sweep looks for a photo of
//     artists without one, by name at MusicBrainz and then at Wikidata and
//     Wikimedia Commons, whether they have links or not. It compares the links to
//     tell namesakes apart, so a new link can give an artist a photo, or keep one
//     away.
//   - Only with ENABLE_ARTIST_LOCATION_SWEEP=1: the location sweep reads the
//     Bandcamp page of artists with a Bandcamp link and no city.
//   - Spotify is asked only by backfill-spotify-images, which a person runs.
//   - Only with ENABLE_ARTIST_LINKS_SWEEP=1: the links sweep asks MusicBrainz
//     about artists that lack a link, so this makes it ask less.
package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
)

type options struct {
	mbtool.ApplyOptions

	fillsPath   string
	excludePath string
	dumpDir     string
	undoPath    string
	// correctionsPath stands in place of fillsPath.
	correctionsPath string
	list            bool
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("apply-musicbrainz-fills", flag.ContinueOnError)
	o.AddFlags(flags)
	flags.StringVar(&o.fillsPath, "fills", "", "The reviewed report of propose-musicbrainz-fills to save from")
	flags.StringVar(&o.excludePath, "exclude", "", "With --fills: a JSON list of the proposals to leave out; [] for none")
	flags.StringVar(&o.dumpDir, "dump", "", "With --fills: the unpacked MusicBrainz download the report was made from")
	flags.StringVar(&o.correctionsPath, "corrections", "", "Instead of --fills: a JSON list of stored values to replace")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --fills: the record of the run to undo")
	flags.BoolVar(&o.list, "list", false, "Print every value of the plan and every one left out, not the counts alone")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.Check(flags); err != nil {
		return options{}, err
	}
	sources := slices.DeleteFunc([]string{o.fillsPath, o.correctionsPath, o.undoPath}, func(path string) bool { return path == "" })
	switch {
	case len(sources) != 1:
		return options{}, errors.New("give one of --fills <report>, --corrections <list> and --undo <record>")
	case (o.fillsPath == "") != (o.dumpDir == ""):
		return options{}, errors.New("--dump <directory> goes with --fills, and --fills needs it")
	case (o.fillsPath == "") != (o.excludePath == ""):
		return options{}, errors.New("--exclude <list> goes with --fills, and --fills needs it; give a file with [] to leave nothing out")
	}
	return o, nil
}

func main() {
	opts, err := parseOptions(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		log.Fatal(err)
	}
	if err := mbtool.Connect(opts.EnvFile, db.Connect); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, db.GetDB(), os.Getenv(config.EnvEnvironment), opts, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// source is what a run plans from: a report to save, a list of corrections, or a
// run to undo.
type source struct {
	title, intro string
	// list prints every value without --list, for a source with few that replace
	// something.
	list bool
	plan func(stored) plan
}

func openSource(ctx context.Context, opts options, target string) (source, error) {
	switch {
	case opts.undoPath != "":
		return openSaved(opts.undoPath, target)
	case opts.correctionsPath != "":
		return openCorrections(opts.correctionsPath)
	}
	return openFills(ctx, opts, target)
}

func openFills(ctx context.Context, opts options, target string) (source, error) {
	r, err := fills.Read(opts.fillsPath)
	if err != nil {
		return source{}, err
	}
	if r.Database != target {
		return source{}, fmt.Errorf("the report was made from %q, not from this database, %q", r.Database, target)
	}
	exclusions, err := readExclusions(opts.excludePath, r)
	if err != nil {
		return source{}, err
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return source{}, err
	}
	if !dump.ExportedAt.Equal(r.Download.ExportedAt) {
		return source{}, fmt.Errorf("the report was made from the download exported %s, not %s",
			r.Download.ExportedAt.UTC().Format(time.RFC3339), dump.ExportedAt.UTC().Format(time.RFC3339))
	}
	c := choose(r, exclusions.entries)
	mbids := make([]string, len(c.artists))
	for i, a := range c.artists {
		mbids[i] = a.mbid
	}
	merged, err := dump.MergedArtistIDs(ctx, mbids)
	if err != nil {
		return source{}, err
	}
	theirs, err := dump.LoadArtists(ctx, mbids)
	if err != nil {
		return source{}, err
	}
	for i := range c.artists {
		a := &c.artists[i]
		if a.their = theirs.ByID[a.mbid]; a.their == nil {
			return source{}, fmt.Errorf("the download has no artist %s, which the report has for artist %d", a.mbid, a.artistID)
		}
	}
	return source{
		title: "fill from MusicBrainz",
		intro: fmt.Sprintf("Report: %s, made %s\n%s", opts.fillsPath, r.GeneratedAt.UTC().Format(time.RFC3339), c.describe(exclusions, opts.list)),
		plan: func(now stored) plan {
			p := planSave(c.artists, merged, now)
			p.Exclusions = exclusions.digest
			return p
		},
	}, nil
}

func (c chosen) describe(exclusions exclusionList, list bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "To save from it: %d links and %d places, of %d artists\n", c.links, c.places, len(c.artists))
	fmt.Fprintf(&b, "Places left out by rule: %d (birthplace only: %d, began elsewhere: %d, of these both: %d)\n",
		len(c.placesByRule), c.birthplaces, c.apart, c.both)
	if list {
		for _, line := range c.placesByRule {
			fmt.Fprintf(&b, "  %s\n", line)
		}
	}

	byReason, artists := map[string][]excludedValue{}, map[uint]bool{}
	for _, x := range c.excluded {
		byReason[x.reason] = append(byReason[x.reason], x)
		artists[x.artistID] = true
	}
	fmt.Fprintf(&b, "Left out by --exclude (%d entries, digest %s): %d values of %d artists\n",
		len(exclusions.entries), exclusions.digest, len(c.excluded), len(artists))
	reasons := slices.SortedFunc(maps.Keys(byReason), func(x, y string) int {
		return cmp.Or(len(byReason[y])-len(byReason[x]), strings.Compare(x, y))
	})
	for _, reason := range reasons {
		fmt.Fprintf(&b, "  %6d  %q\n", len(byReason[reason]), reason)
		if list {
			for _, x := range byReason[reason] {
				fmt.Fprintf(&b, "            artist %d %q, %s\n", x.artistID, x.name, x.field)
			}
		}
	}
	var without []string
	for _, x := range exclusions.entries {
		if !slices.ContainsFunc(c.excluded, func(v excludedValue) bool { return v.artistID == x.ArtistID && x.matches(v.field) }) {
			without = append(without, fmt.Sprintf("  artist %d %q, %s\n", x.ArtistID, x.Name, x.Field))
		}
	}
	if len(without) > 0 {
		fmt.Fprintf(&b, "Entries of it that leave out no value, for a place left out by rule or an artist without a proposal: %d\n%s", len(without), strings.Join(without, ""))
	}
	return b.String()
}

func openCorrections(path string) (source, error) {
	list, replacements, err := readCorrections(path)
	if err != nil {
		return source{}, err
	}
	parts := map[string]int{}
	for _, c := range list {
		parts[c.Part]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Corrections: %s, %d entries, %d changes with each place as one\n", path, len(list), len(replacements))
	for _, part := range mbtool.SortedKeys(parts) {
		fmt.Fprintf(&b, "  %6d  %q\n", parts[part], part)
	}
	var inPart []string
	for _, r := range replacements {
		if r.field == placeField && len(r.after) < len(placeParts) {
			inPart = append(inPart, fmt.Sprint(r.artistID))
		}
	}
	if len(inPart) > 0 {
		fmt.Fprintf(&b, "Places of which the list names a part, so that the rest stays as it is stored now; read the whole below: artists %s\n", strings.Join(inPart, ", "))
	}
	return source{title: "corrections", intro: b.String(), list: true, plan: func(now stored) plan { return planCorrections(replacements, now) }}, nil
}

func openSaved(path, target string) (source, error) {
	saved, applied, err := mbtool.ReadSaved(path, checkSaved)
	if err != nil {
		return source{}, err
	}
	if saved.Target != target {
		return source{}, fmt.Errorf("the save was made on %q, not on this database, %q", saved.Target, target)
	}
	s := source{
		title: "undo",
		intro: fmt.Sprintf("Record: %s, plan %q, %d saved\n", path, saved.Plan, len(saved.Changes)),
		list:  saved.Kind == mbtool.KindCorrect,
		plan:  func(now stored) plan { return planUndo(saved.Changes, now) },
	}
	if !applied {
		s.intro += "NOTE: the record does not say that this save was committed. A value it lists may have come from another writer.\n"
	}
	return s, nil
}

// run prints the plan and, on confirm, applies it. An error before the commit
// means nothing was written.
func run(ctx context.Context, database *gorm.DB, environment string, opts options, w io.Writer) error {
	database = mbtool.QuietSession(ctx, database)
	target, err := mbtool.Target(database, environment)
	if err != nil {
		return err
	}
	from, err := openSource(ctx, opts, target)
	if err != nil {
		return err
	}
	list := opts.list || from.list
	return mbtool.ApplyRun[change, plan]{
		Title: "Links and places of our artists: " + from.title, Target: target, Intro: from.intro,
		Make: func(tx *gorm.DB) (plan, error) {
			now, err := loadStored(tx)
			if err != nil {
				return plan{}, err
			}
			return from.plan(now), nil
		},
		Print: func(out *bytes.Buffer, p plan) { printPlan(out, p, list) },
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p, list)
			return printEffects(out, tx, p)
		},
	}.Run(database, opts.ApplyOptions, w)
}

// allFields are in the order they are printed.
var allFields = append(slices.Clone(fills.LinkFields), placeField)

// printPlan counts the changes by field and the skips by reason, and names the
// artist of each skip. Values and names are quoted, which also escapes
// characters that could rewrite or reorder the line.
func printPlan(out *bytes.Buffer, p plan, list bool) {
	verb := map[string]string{mbtool.KindSave: "save", mbtool.KindCorrect: "replace", mbtool.KindUndo: "take back"}[p.Kind]
	perField := map[string]int{}
	for _, c := range p.Changes {
		perField[c.Field]++
	}
	fmt.Fprintf(out, "To %s: %d values of %d artists\n", verb, len(p.Changes), len(artistsOf(p.Changes, func(change) bool { return true })))
	for _, field := range allFields {
		fmt.Fprintf(out, "  %-10s %6d\n", field, perField[field])
	}
	if list {
		for _, c := range p.Changes {
			fmt.Fprintf(out, "  artist %d %q, %s: %s -> %s", c.ArtistID, c.Name, c.Field, c.Before, c.After)
			if was, is := shared.DerefOrEmpty(c.Before["metro"]), shared.DerefOrEmpty(c.After["metro"]); was != is {
				fmt.Fprintf(out, ", metro %q -> %q", was, is)
			}
			if len(c.AlsoHeldBy) > 0 && p.Kind == mbtool.KindCorrect {
				fmt.Fprintf(out, " (the old link is also at %d)", c.AlsoHeldBy)
			}
			fmt.Fprintln(out)
		}
	}
	fmt.Fprintf(out, "\nSkipped now: %d values\n", len(p.Skips))
	reasons := slices.Clone(skipReasons)
	for _, s := range p.Skips {
		if !slices.Contains(reasons, s.Reason) {
			reasons = append(reasons, s.Reason)
		}
	}
	for _, reason := range reasons {
		var found []skip
		for _, s := range p.Skips {
			if s.Reason == reason {
				found = append(found, s)
			}
		}
		if len(found) == 0 {
			continue
		}
		fmt.Fprintf(out, "  %s: %d\n", reason, len(found))
		// After a save that is every value of the report.
		if reason == skipSaved && !list {
			continue
		}
		for _, s := range found {
			fmt.Fprintf(out, "    artist %d %q, %s", s.ArtistID, s.Name, s.Field)
			if s.Detail != "" {
				fmt.Fprintf(out, " (%s)", s.Detail)
			}
			fmt.Fprintln(out)
		}
	}
	fmt.Fprintln(out)
}

func artistsOf(changes []change, where func(change) bool) []uint {
	var ids []uint
	for _, c := range changes {
		if where(c) {
			ids = append(ids, c.ArtistID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// recentDays is how far back an artist counts as recent for the scene email,
// which goes out weekly.
const recentDays = 7

// printEffects says what follows from the plan beyond the columns.
func printEffects(out *bytes.Buffer, tx *gorm.DB, p plan) error {
	if len(p.Changes) == 0 {
		return nil
	}
	pages := artistsOf(p.Changes, func(change) bool { return true })
	fmt.Fprintf(out, `What follows on the server:
  artist pages with a new date in the sitemap, sent to IndexNow where INDEXNOW_KEY is set: %d
  No page is refreshed at once: each shows the change when its cached copy has expired, an hour at most.
`, len(pages))
	if p.Kind == mbtool.KindUndo {
		fmt.Fprint(out, "  A photo or a city that a job made from one of these values stays.\n")
		if !slices.ContainsFunc(p.Changes, func(c change) bool { return !c.After.blank() }) {
			fmt.Fprintln(out)
			return nil
		}
	}
	if p.Kind == mbtool.KindCorrect {
		if err := printLeftBehind(out, tx, p); err != nil {
			return err
		}
	}
	places := artistsOf(p.Changes, func(c change) bool { return c.Field == placeField && !c.After.blank() })
	inMetro := artistsOf(p.Changes, func(c change) bool { return c.Field == placeField && c.After["metro"] != nil })
	var recent int64
	if len(places) > 0 {
		if err := tx.Raw(`SELECT count(*) FROM artists WHERE id IN ? AND created_at > now() - make_interval(days => ?)`, places, recentDays).
			Scan(&recent).Error; err != nil {
			return fmt.Errorf("counting recent artists: %w", err)
		}
	}
	cleared := ""
	if p.Kind == mbtool.KindSave {
		cleared = `  A Spotify or Bandcamp link that an admin cleared with its button comes back unless --exclude names it,
    since that leaves no history.
`
	}
	fmt.Fprintf(out, `  artists that get a place: %d, of them in a US metro, so on its scene page: %d
  of those with a place, added to the site in the last %d days: %d. The next weekly scene email
    can name them as new bands, to followers of the scene who turned that email on.
    A follower who has had no such email yet, or an older one, can see more of them.
%sBefore --confirm, check the server's switches. With ENABLE_ARTIST_LOCATION_SWEEP=1 it reads the
Bandcamp page of artists with a Bandcamp link and no city. With ENABLE_IMAGE_ENRICH_SWEEP=1 it looks
for photos through MusicBrainz, Wikidata and Commons, and compares these links to tell namesakes apart.

`, len(places), len(inMetro), recentDays, recent, cleared)
	return nil
}

// printLeftBehind names the artists that keep something made from a link that is
// replaced, which may be another band's. The API leaves it too.
func printLeftBehind(out *bytes.Buffer, tx *gorm.DB, p plan) error {
	for _, kept := range []struct{ field, what, condition string }{
		{"bandcamp", "an album player, which the page goes on showing", "coalesce(btrim(bandcamp_embed_url), '') <> ''"},
		{"spotify", "a photo from Spotify", "image_source = 'spotify' AND coalesce(btrim(image_url), '') <> ''"},
	} {
		ids := artistsOf(p.Changes, func(c change) bool { return c.Field == kept.field && !c.Before.blank() })
		if len(ids) == 0 {
			continue
		}
		var rows []struct {
			ID         uint
			Name, Link string
		}
		if err := tx.Raw(`SELECT id, name, CASE WHEN ? = 'bandcamp' THEN bandcamp_embed_url ELSE image_url END AS link
			FROM artists WHERE id IN ? AND `+kept.condition+` ORDER BY id`, kept.field, ids).Scan(&rows).Error; err != nil {
			return fmt.Errorf("reading what stays: %w", err)
		}
		fmt.Fprintf(out, "  artists with a new %s link that keep %s: %d\n", kept.field, kept.what, len(rows))
		for _, r := range rows {
			fmt.Fprintf(out, "    artist %d %q, %q\n", r.ID, r.Name, r.Link)
		}
	}
	return nil
}
