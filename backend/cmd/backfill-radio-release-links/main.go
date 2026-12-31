// Command backfill-radio-release-links judges every existing
// radio_plays.release_id and clears or relinks the ones it refuses. A play with
// a linked artist keeps a release credited to that artist (any artist_releases
// role); otherwise it is relinked when exactly one release with the play's
// album title credits the artist, and cleared when none or several do. A play
// without a linked artist keeps or gets a release only when the album title
// matches exactly one catalog release whose only credited artist has the play's
// artist name, and is cleared otherwise. This is stricter than the matcher,
// which links the lowest-id credited release and never re-judges a play that
// keeps its artist (see catalog.BackfillRadioReleaseLinks). A release whose
// release_link_source is 'admin' (set through the admin link-play endpoint)
// is kept and never judged. So is a link that --keep lists as reviewed by a
// person, while the play still has that release; a listed play that is gone or
// now has another release or none is reported and judged as usual. Plays and
// releases are never deleted, and no column but release_id and
// release_link_source changes: a relink is marked 'backfill' and a removal
// clears the source. A change to a link that a link_radio_play audit row names
// but that is not marked 'admin' is listed in full. The summary counts the
// scanned links by release_link_source.
//
// Usage:
//
//	go run ./cmd/backfill-radio-release-links                                # dry-run (default)
//	go run ./cmd/backfill-radio-release-links --out plan.csv                 # dry-run, full change list to a file
//	go run ./cmd/backfill-radio-release-links --confirm --plan plan.csv --out changes.csv  # apply the reviewed plan
//	go run ./cmd/backfill-radio-release-links --keep keep.csv --out plan.csv # dry-run that keeps the reviewed links (play_id,release_id)
//	go run ./cmd/backfill-radio-release-links --confirm --keep keep.csv --plan plan.csv --out changes.csv  # apply that plan
//	go run ./cmd/backfill-radio-release-links --undo changes.csv             # dry-run of undoing a live run
//	go run ./cmd/backfill-radio-release-links --undo changes.csv --confirm   # undo it
//	go run ./cmd/backfill-radio-release-links --verbose                      # every change on stdout
//	go run ./cmd/backfill-radio-release-links --limit 500                    # cap plays scanned
//	go run ./cmd/backfill-radio-release-links --env .env.stage               # target a specific env
//
// The dry run reads inside a READ ONLY transaction, so the server refuses any
// write. A live run needs --out: the full change list (play, outcome, the
// release it had, the release it gets) is written to that new file before any
// UPDATE, and a failed write removes the file and aborts the run. It also
// needs --plan, and aborts unless its change list equals that reviewed dry-run
// plan row for row. The comparison is also what refuses a missing or different
// keep list; it lets one pass that differs only in entries the rules keep
// anyway, since the changes are then the same. Evaluation and writes share one
// REPEATABLE READ transaction: every play is judged as of one snapshot, and if
// another session changes a play this run updates, nothing is applied and the
// run can be repeated. When a live run fails before COMMIT, --out is renamed
// <out>.NOT-APPLIED; when COMMIT itself fails, the outcome is unknown, --out
// keeps its name, and --undo with it as a dry run shows which changes are on
// the rows. The changes go to the server in two UPDATE statements whatever
// their number, so the changed rows stay locked for a few round trips;
// meanwhile a radio job can add new plays, and waits only if it writes a play
// the run changes, also when it imports that play again.
//
// --undo takes the --out file of a live run and gives each listed play its
// from_release_id and from_source back, but only while the play still has
// exactly what the run left: to_release_id with source 'backfill' after a
// relink, no release and no source after a removal. A play that is gone, was
// changed since, already has its earlier link, or whose earlier release no
// longer exists is skipped and listed. A restored play that has another linked
// artist than at the run is listed too. If a play has another episode_id than
// the list says, the list comes from another database and the undo refuses it
// whole. The writes share one REPEATABLE READ transaction, as in a live run.
package main

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/shared"
)

const (
	// removalSampleSize and relinkSampleSize bound the rows listed without
	// --verbose.
	removalSampleSize = 50
	relinkSampleSize  = 20
	// notAppliedSuffix marks the change list of a live run that rolled back.
	notAppliedSuffix = ".NOT-APPLIED"
)

// runOptions are the parsed command-line choices run acts on.
type runOptions struct {
	confirm bool
	verbose bool
	limit   int
	// outPath, when set, receives the full change list as CSV. Required with
	// confirm.
	outPath string
	// planPath names a reviewed dry-run change list the live change list must
	// equal. Required with confirm.
	planPath string
	// keepPath, when set, names a list of reviewed links the run keeps.
	keepPath string
	// undoPath, when set, names the change list of the live run to undo; the
	// command then judges nothing.
	undoPath string
	// envPath is the --env file main loads; the commands this one tells the
	// operator to run next name it, so that they reach the same database.
	envPath string
}

func main() {
	var opts runOptions
	flag.BoolVar(&opts.confirm, "confirm", false, "Apply changes (default: dry-run only); requires --plan and --out, except with --undo")
	flag.BoolVar(&opts.verbose, "verbose", false, "Print every removal and relink, or with --undo every restored link")
	flag.IntVar(&opts.limit, "limit", 0, "Max plays scanned, lowest id first (0 = all)")
	flag.StringVar(&opts.outPath, "out", "", "New file to receive every change as CSV (required with --confirm)")
	flag.StringVar(&opts.planPath, "plan", "", "Reviewed dry-run --out file (required with --confirm): abort unless the live change list equals it")
	flag.StringVar(&opts.keepPath, "keep", "", "CSV with the header play_id,release_id: reviewed links to keep; a live run needs the list of its dry run")
	flag.StringVar(&opts.undoPath, "undo", "", "The --out file of a live run: give its plays their earlier links back (dry-run without --confirm)")
	flag.StringVar(&opts.envPath, "env", "", "Path to a .env file whose values override the shell; without it, .env.development or else .env fills only unset variables")
	flag.Parse()

	if err := errors.Join(validateArguments(flag.CommandLine), validateOptions(opts)); err != nil {
		log.Fatal(err)
	}

	loadEnv(opts.envPath)

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	mode := "DRY RUN"
	if opts.confirm {
		mode = "LIVE"
	}
	action := "Backfill"
	if opts.undoPath != "" {
		action = "Undo"
	}
	fmt.Printf("=== Radio Release Links %s (%s) ===\n", action, mode)
	// The resolved target prints before connecting; check it before trusting
	// a live run's output.
	fmt.Printf("Target: ENVIRONMENT=%q  db=%s\n\n", os.Getenv(config.EnvEnvironment), redactDatabaseURL(cfg.Database.URL))

	if err := db.Connect(cfg); err != nil {
		log.Fatalf("connect db: %v", err)
	}

	execute := run
	if opts.undoPath != "" {
		execute = runUndo
	}
	if err := execute(db.GetDB(), opts, os.Stdout); err != nil {
		if shared.IsSerializationFailure(err) || shared.IsDeadlock(err) {
			log.Fatalf("%s: another session changed a play this run updates; nothing was applied; re-run (%v)", strings.ToLower(action), err)
		}
		log.Fatalf("%s: %v", strings.ToLower(action), err)
	}
}

// loadEnv loads an explicit --env file over the shell's environment, or else
// the first of .env.development / .env without overriding it.
func loadEnv(envFile string) {
	if envFile != "" {
		if err := godotenv.Overload(envFile); err != nil {
			log.Fatalf("load env file %s: %v", envFile, err)
		}
		log.Printf("loaded env from %s", envFile)
		return
	}
	for _, ef := range []string{".env.development", ".env"} {
		if err := godotenv.Load(ef); err == nil {
			log.Printf("loaded env from %s", ef)
			return
		}
	}
	log.Println("no .env loaded; using process environment")
}

// validateArguments rejects a command line that would silently lose an option:
// flag parsing stops at the first argument that is not a flag, and an empty
// value (an unset shell variable) reads as an option that was not given.
func validateArguments(flags *flag.FlagSet) error {
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q; every option after it would be ignored", flags.Arg(0))
	}
	var err error
	flags.Visit(func(f *flag.Flag) {
		if f.Value.String() == "" {
			err = errors.Join(err, fmt.Errorf("--%s has an empty value", f.Name))
		}
	})
	return err
}

// validateOptions rejects flag combinations the command refuses to run.
func validateOptions(opts runOptions) error {
	switch {
	case opts.undoPath != "":
		if opts.outPath != "" || opts.planPath != "" || opts.keepPath != "" || opts.limit != 0 {
			return errors.New("--undo takes the whole change list and goes only with --confirm, --verbose and --env")
		}
	case opts.confirm && opts.outPath == "":
		return errors.New("--confirm requires --out <new file>: the change list is the record needed to undo the run")
	case opts.planPath != "" && !opts.confirm:
		return errors.New("--plan applies only with --confirm")
	case opts.confirm && opts.planPath == "":
		return errors.New("--confirm requires --plan <dry-run file>: only that comparison notices a change since the review, or a keep list that is missing or different")
	case opts.limit < 0:
		return errors.New("--limit must be 0 (all) or positive")
	}
	return nil
}

// run evaluates (and with confirm, applies) the backfill and prints the report.
func run(database *gorm.DB, opts runOptions, out io.Writer) error {
	if err := validateOptions(opts); err != nil {
		return err
	}
	var plan [][]string
	if opts.planPath != "" {
		var err error
		if plan, err = readChangeList(opts.planPath); err != nil {
			return err
		}
	}
	backfill := catalog.RadioReleaseLinkBackfillOptions{DryRun: !opts.confirm, Limit: opts.limit}
	if opts.keepPath != "" {
		var err error
		if backfill.Reviewed, err = readKeepList(opts.keepPath); err != nil {
			return err
		}
	}
	wroteChangeList := false
	if opts.confirm {
		backfill.BeforeApply = func(r *catalog.RadioReleaseLinkReport) error {
			rows := changeListRows(r.Changes)
			if plan != nil {
				if diff := diffChangeLists(plan, rows); diff != "" {
					return fmt.Errorf("the change list differs from the reviewed plan %s (%s); nothing was applied; a live run needs the --env, --keep and --limit of its dry run", opts.planPath, diff)
				}
			}
			if err := writeChangeList(opts.outPath, rows); err != nil {
				return err
			}
			wroteChangeList = true
			return nil
		}
	}
	report, err := catalog.BackfillRadioReleaseLinks(database, backfill)
	if err != nil {
		if errors.Is(err, catalog.ErrRadioReleaseLinkCommitUnknown) {
			return fmt.Errorf("%w; %s lists every change the run tried; a dry run with %s--undo %s shows which of them are on the rows", err, opts.outPath, envFlag(opts), opts.outPath)
		}
		if wroteChangeList {
			return markNotApplied(opts.outPath, err)
		}
		return err
	}
	if !opts.confirm && opts.outPath != "" {
		if err := writeChangeList(opts.outPath, changeListRows(report.Changes)); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(out, formatReport(report, len(backfill.Reviewed), opts)); err != nil {
		if opts.confirm {
			return fmt.Errorf("changes are committed and listed in %s; printing the report failed: %w", opts.outPath, err)
		}
		return err
	}
	return nil
}

// markNotApplied renames a change list whose run rolled back to
// <path>.NOT-APPLIED, never over an existing file, and adds that to the run's
// error.
func markNotApplied(path string, runErr error) error {
	renamed := path + notAppliedSuffix
	if _, err := os.Lstat(renamed); err == nil {
		return fmt.Errorf("%w; none of the changes listed in %s were applied (not renamed: %s exists)", runErr, path, renamed)
	}
	if err := os.Rename(path, renamed); err != nil {
		return fmt.Errorf("%w; none of the changes listed in %s were applied (renaming it failed: %w)", runErr, path, err)
	}
	return fmt.Errorf("%w; none of the changes listed in %s were applied", runErr, renamed)
}

// changeListHeader names the columns of a file that outlives the run: --undo
// reads it back, possibly with a later build. A changed column or outcome name
// needs a reader for the files written before it.
var changeListHeader = []string{"play_id", "outcome", "artist_id", "from_release_id", "to_release_id", "admin_set", "from_source", "episode_id"}

// changeListRows renders changes as CSV rows, header first.
func changeListRows(changes []catalog.RadioReleaseLinkChange) [][]string {
	rows := [][]string{changeListHeader}
	for _, c := range changes {
		artistID, toRelease := "", ""
		if c.ArtistID != nil {
			artistID = strconv.FormatUint(uint64(*c.ArtistID), 10)
		}
		if c.NewReleaseID != nil {
			toRelease = strconv.FormatUint(uint64(*c.NewReleaseID), 10)
		}
		rows = append(rows, []string{
			strconv.FormatUint(uint64(c.PlayID), 10), string(c.Outcome), artistID,
			strconv.FormatUint(uint64(c.CurrentReleaseID), 10), toRelease, strconv.FormatBool(c.AdminSet),
			c.CurrentReleaseLinkSource, strconv.FormatUint(uint64(c.EpisodeID), 10),
		})
	}
	return rows
}

// diffChangeLists describes how two change lists differ, or returns "" when
// they hold the same rows.
func diffChangeLists(plan, live [][]string) string {
	count := func(rows [][]string) map[string]int {
		m := make(map[string]int, len(rows))
		for _, row := range rows {
			m[strings.Join(row, ",")]++
		}
		return m
	}
	planned, applied := count(plan), count(live)
	missing, unplanned := 0, 0
	for row, n := range planned {
		missing += max(0, n-applied[row])
	}
	for row, n := range applied {
		unplanned += max(0, n-planned[row])
	}
	if missing == 0 && unplanned == 0 {
		return ""
	}
	return fmt.Sprintf("%d planned rows absent, %d rows not in the plan", missing, unplanned)
}

// readChangeList reads a file writeChangeList wrote, header row included.
func readChangeList(path string) ([][]string, error) {
	rows, err := readCSV(path, changeListHeader)
	if err != nil {
		return nil, fmt.Errorf("change list: %w", err)
	}
	return rows, nil
}

// readCSV reads a whole CSV file whose first row must be header; the rows it
// returns include that row.
func readCSV(path string, header []string) (rows [][]string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening: %w", err)
	}
	defer func() {
		if closeErr := f.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("closing: %w", closeErr)
		}
	}()
	rows, err = csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if len(rows) == 0 || !slices.Equal(rows[0], header) {
		return nil, fmt.Errorf("%s must start with the header %s", path, strings.Join(header, ","))
	}
	return rows, nil
}

// writeChangeList writes rows as CSV to a file that must not exist yet, and
// syncs the file and its directory entry to disk. On any failure after
// creating the file it removes it.
func writeChangeList(path string, rows [][]string) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("creating change list: %w", err)
	}
	defer func() {
		if closeErr := f.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("closing change list: %w", closeErr)
		}
		if err != nil {
			if removeErr := os.Remove(path); removeErr != nil {
				err = fmt.Errorf("%w (removing the partial change list failed: %w)", err, removeErr)
			}
		}
	}()
	if err := csv.NewWriter(f).WriteAll(rows); err != nil {
		return fmt.Errorf("writing change list: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("syncing change list: %w", err)
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(dir string) (err error) {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("opening change list directory: %w", err)
	}
	defer func() {
		if closeErr := d.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("closing change list directory: %w", closeErr)
		}
	}()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("syncing change list directory: %w", err)
	}
	return nil
}

var outcomeLabels = map[catalog.RadioReleaseLinkOutcome]string{
	catalog.RadioReleaseLinkKeptReviewed:           "Kept: on the reviewed list",
	catalog.RadioReleaseLinkKeptAdmin:              "Kept: an admin chose the release (never judged)",
	catalog.RadioReleaseLinkKeptCredited:           "Kept: release credited to the play's artist",
	catalog.RadioReleaseLinkKeptUniqueTitle:        "Kept: no artist link, unique title, sole credit has the play's artist name",
	catalog.RadioReleaseLinkRemovedNotCredited:     "Removed: release not credited to the play's artist, none with the title is",
	catalog.RadioReleaseLinkRemovedSeveralCredited: "Removed: release not credited to the play's artist, several with the title are",
	catalog.RadioReleaseLinkRemovedUnlinkedArtist:  "Removed: no artist link, rule picks no release (shared title, credits, or name)",
	catalog.RadioReleaseLinkRelinkedCredited:       "Relinked: to the one release with the title credited to the play's artist",
	catalog.RadioReleaseLinkRelinkedUniqueTitle:    "Relinked: no artist link, to the unique title whose sole credit matches",
}

// sourceOrder lists every release_link_source in report order; "" is a
// release link that carries no source.
var sourceOrder = append(slices.Clone(catalogm.RadioPlayReleaseLinkSources), "")

// formatReport renders the run's report; reviewed is the number of entries on
// the keep list.
func formatReport(r *catalog.RadioReleaseLinkReport, reviewed int, opts runOptions) string {
	out := &strings.Builder{}
	fmt.Fprintln(out, "=== Summary ===")
	fmt.Fprintf(out, "Plays with a release link scanned: %d\n", r.Scanned)
	for _, outcome := range catalog.RadioReleaseLinkOutcomes {
		fmt.Fprintf(out, "  %-82s %d\n", outcomeLabels[outcome]+":", r.Counts[outcome])
	}
	fmt.Fprintln(out, "By release_link_source (who chose the release):")
	for _, source := range sourceOrder {
		label := source
		if label == "" {
			label = "no source"
		}
		fmt.Fprintf(out, "  %-82s %d\n", label+":", r.SourceCounts[source])
	}
	fmt.Fprintln(out)
	if opts.keepPath != "" {
		writeKeepListReport(out, r, reviewed, opts.keepPath)
	}

	var adminSet []catalog.RadioReleaseLinkChange
	for _, c := range r.Changes {
		if c.AdminSet {
			adminSet = append(adminSet, c)
		}
	}
	fmt.Fprintf(out, "--- Changes to links with a link_radio_play audit row (all %d; audit writes are best effort) ---\n", len(adminSet))
	writeChanges(out, adminSet)

	if opts.verbose {
		fmt.Fprintf(out, "--- Every removal and relink (%d) ---\n", len(r.Changes))
		writeChanges(out, r.Changes)
	} else {
		removalGroups := make([][]catalog.RadioReleaseLinkChange, 0, len(catalog.RadioReleaseLinkOutcomes))
		var relinks []catalog.RadioReleaseLinkChange
		removals := 0
		for _, outcome := range catalog.RadioReleaseLinkOutcomes {
			group := changesWithOutcome(r.Changes, outcome)
			switch {
			case outcome.IsRemoval():
				removalGroups = append(removalGroups, group)
				removals += len(group)
			case outcome.IsRelink():
				relinks = append(relinks, group...)
			}
		}
		sample := sampleByGroup(removalGroups, removalSampleSize)
		fmt.Fprintf(out, "--- Sample of removals (%d of %d) ---\n", len(sample), removals)
		writeChanges(out, sample)
		relinkSample := spread(relinks, min(len(relinks), relinkSampleSize))
		fmt.Fprintf(out, "--- Sample of relinks (%d of %d) ---\n", len(relinkSample), len(relinks))
		writeChanges(out, relinkSample)
	}

	switch {
	case opts.confirm:
		fmt.Fprintf(out, "LIVE: release links cleared %d, relinked %d. Every change is listed in %s.\n", r.Cleared, r.Relinked, opts.outPath)
	case opts.outPath != "":
		fmt.Fprintf(out, "DRY RUN: no DB writes. Planned changes are listed in %s. To apply them, run with %s.\n", opts.outPath, liveRunFlags(opts))
	default:
		fmt.Fprintln(out, "DRY RUN: no DB writes. To apply the changes, first repeat this run with --out <new file>; a live run needs that file.")
	}
	return out.String()
}

// liveRunFlags is the command line of the live run that applies the plan this
// dry run wrote.
func liveRunFlags(opts runOptions) string {
	flags := envFlag(opts) + "--confirm --plan " + opts.outPath
	if opts.keepPath != "" {
		flags += " --keep " + opts.keepPath
	}
	if opts.limit > 0 {
		flags += fmt.Sprintf(" --limit %d", opts.limit)
	}
	return flags + " --out <new file>"
}

// envFlag is this run's --env option with a space after it, or "" without one.
func envFlag(opts runOptions) string {
	if opts.envPath == "" {
		return ""
	}
	return "--env " + opts.envPath + " "
}

func writeChanges(out *strings.Builder, changes []catalog.RadioReleaseLinkChange) {
	for _, c := range changes {
		fmt.Fprintln(out, formatChange(c))
	}
	fmt.Fprintln(out)
}

func changesWithOutcome(changes []catalog.RadioReleaseLinkChange, outcome catalog.RadioReleaseLinkOutcome) []catalog.RadioReleaseLinkChange {
	var matched []catalog.RadioReleaseLinkChange
	for _, c := range changes {
		if c.Outcome == outcome {
			matched = append(matched, c)
		}
	}
	return matched
}

func formatChange(c catalog.RadioReleaseLinkChange) string {
	linked := "not linked"
	if c.ArtistID != nil {
		linked = fmt.Sprintf("linked: %q #%d", c.LinkedArtistName, *c.ArtistID)
	}
	credits := "(none)"
	if len(c.CurrentReleaseArtists) > 0 {
		credits = strings.Join(c.CurrentReleaseArtists, "; ")
	}
	line := fmt.Sprintf("  play %d [%s] artist %q (%s) album %q: release %d %q credited to %s",
		c.PlayID, c.Outcome, c.ArtistName, linked, c.AlbumTitle, c.CurrentReleaseID, c.CurrentReleaseTitle, credits)
	if c.NewReleaseID != nil {
		line += fmt.Sprintf(" -> release %d %q", *c.NewReleaseID, c.NewReleaseTitle)
	}
	return line
}

// sampleByGroup picks up to n changes, shared as evenly as the group sizes
// allow (a smaller group cedes its unused share to the others), each group's
// share spread evenly across its play-id order.
func sampleByGroup(groups [][]catalog.RadioReleaseLinkChange, n int) []catalog.RadioReleaseLinkChange {
	shares := make([]int, len(groups))
	for n > 0 {
		gave := false
		for i, g := range groups {
			if n > 0 && shares[i] < len(g) {
				shares[i]++
				n--
				gave = true
			}
		}
		if !gave {
			break
		}
	}
	var picked []catalog.RadioReleaseLinkChange
	for i, g := range groups {
		picked = append(picked, spread(g, shares[i])...)
	}
	return picked
}

// spread returns k items of xs at evenly spaced positions, first item included.
func spread(xs []catalog.RadioReleaseLinkChange, k int) []catalog.RadioReleaseLinkChange {
	picked := make([]catalog.RadioReleaseLinkChange, 0, k)
	for i := 0; i < k; i++ {
		picked = append(picked, xs[i*len(xs)/k])
	}
	return picked
}

// redactDatabaseURL prints a database URL as scheme://***@host:port/db: the
// userinfo becomes *** and the query and fragment are dropped. The host part
// is the text after the LAST '@', so a password holding '@' or '/' stays
// hidden. Empty prints "NOT SET". Input that does not reduce to that shape
// (no scheme, a '?' or '#' before the last '@', or a host part with characters
// outside letters, digits and ._:/-) prints "set (not shown)".
func redactDatabaseURL(raw string) string {
	const notShown = "set (not shown)"
	if raw == "" {
		return "NOT SET"
	}
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || scheme == "" || !onlyChars(scheme, "+.-") {
		return notShown
	}
	userinfo := ""
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		if strings.ContainsAny(rest[:at], "?#") {
			return notShown
		}
		rest = rest[at+1:]
		userinfo = "***@"
	}
	if cut := strings.IndexAny(rest, "?#"); cut >= 0 {
		rest = rest[:cut]
	}
	if rest == "" || !onlyChars(rest, "._:/-") {
		return notShown
	}
	return scheme + "://" + userinfo + rest
}

// onlyChars reports whether s holds only ASCII letters, digits and extra.
func onlyChars(s, extra string) bool {
	for _, r := range s {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlnum && !strings.ContainsRune(extra, r) {
			return false
		}
	}
	return true
}
