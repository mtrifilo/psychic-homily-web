// stage-seed writes named, repeatable test scenarios to the STAGE database, so
// an agent signed in as a stage test account (see stage-sign-in-link) can see
// a feature working with data stage does not otherwise have.
//
// It writes only rows owned by the two stage test accounts and catalogue rows
// it creates and marks itself (data_source "stage_seed"): a test venue (and
// annex) and test artists named "PSY Stage Test ...", and their shows with the
// text-only names they bill. A
// scenario may store its shows untitled, as real listings are, so a show is
// found by its marker or its bill, never by its title. clean removes exactly
// those rows, with the link and community label that nightly jobs derive from a
// bill two test artists share, and refuses if any other row points at them. It
// reads stage's database address from Railway at run time, keeps it in
// memory, and refuses unless Railway describes stage and the database is not
// production's (internal/stageguard).
//
// The rows stay on stage until someone cleans them, and a stage-to-production
// database restore copies them like any other stage row. Run clean --all
// before such a restore; the tool cannot reach production to clean there.
//
// Every run is a dry run that prints what it would change unless --confirm is
// given. Each scenario ends with one "result ..." line of key=value pairs
// (venue id and slug, day, show ids or slugs) for a driver to read. Run from
// backend/, where the Railway CLI is linked:
//
//	go run ./cmd/stage-seed venue-alert                 # dry run
//	go run ./cmd/stage-seed venue-alert --confirm
//	go run ./cmd/stage-seed venue-alert --cancelled --moved --past --confirm
//	go run ./cmd/stage-seed saved-shows --confirm
//	go run ./cmd/stage-seed party-nights --confirm
//	go run ./cmd/stage-seed clean --instance b --confirm
//	go run ./cmd/stage-seed clean --all --confirm
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/stageguard"
)

const cleanCommand = "clean"

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, stageguard.RailwayVariables, stageguard.OpenDatabase, time.Now); err != nil {
		fmt.Fprintf(os.Stderr, "stage-seed: %v\n", err)
		os.Exit(1)
	}
}

// job is one parsed run: a scenario to apply or a clean, over one instance.
type job struct {
	command  string
	scenario scenario
	in       instance
	all      bool
	dryRun   bool
}

func usage() string {
	return fmt.Sprintf("usage: stage-seed <%s|%s> [--instance a] [--confirm] [options]",
		strings.Join(scenarioNames(), "|"), cleanCommand)
}

func parseJob(args []string, stderr io.Writer) (job, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return job{}, errors.New(usage())
	}
	j := job{command: args[0]}
	fs := flag.NewFlagSet("stage-seed "+j.command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if j.command != cleanCommand {
		newScenario, ok := scenarios[j.command]
		if !ok {
			return job{}, fmt.Errorf("unknown scenario %q; %s", j.command, usage())
		}
		j.scenario = newScenario()
		j.scenario.register(fs)
	} else {
		fs.BoolVar(&j.all, "all", false, "remove the tool rows of every instance")
	}
	rawInstance := fs.String("instance", "", "independent set of test rows, 1 to 8 lower-case letters or digits (default a)")
	confirm := fs.Bool("confirm", false, "write; without it the run only prints what it would change")
	dryRun := fs.Bool("dry-run", false, "print what would change and write nothing (the default)")
	if err := fs.Parse(args[1:]); err != nil {
		return job{}, err
	}
	if fs.NArg() > 0 {
		return job{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *confirm && *dryRun {
		return job{}, errors.New("choose one of --confirm and --dry-run")
	}
	j.dryRun = !*confirm
	if j.all && *rawInstance != "" {
		return job{}, errors.New("choose one of --all and --instance")
	}
	if !j.all {
		name := *rawInstance
		if name == "" {
			name = "a"
		}
		in, err := parseInstance(name)
		if err != nil {
			return job{}, err
		}
		j.in = in
	}
	return j, nil
}

// run returns errors with every secret it read replaced, so main can print
// them.
func run(args []string, stdout, stderr io.Writer, variables stageguard.VariableSource,
	openDatabase stageguard.DatabaseOpener, now func() time.Time) (err error) {
	var secrets []string
	defer func() {
		if err != nil {
			err = errors.New(stageguard.Scrub(err.Error(), secrets))
		}
	}()

	j, err := parseJob(args, stderr)
	if err != nil {
		return err
	}
	stage, err := stageguard.Resolve(variables)
	secrets = append(secrets, stage.Secrets()...)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "Target: %s\n", stage.Describe())

	conn, err := openDatabase(stage.Target.DatabaseURL)
	if err != nil {
		return err
	}
	defer stageguard.CloseDatabase(conn)
	return execute(conn, stdout, j, now())
}

// execute resolves the two test accounts and runs j in one transaction. It is
// the whole run below the stage checks, so tests drive it against a local
// database.
func execute(conn *gorm.DB, out io.Writer, j job, now time.Time) error {
	loc, err := time.LoadLocation(venueTimezone)
	if err != nil {
		return fmt.Errorf("load %s: %w", venueTimezone, err)
	}
	return inTransaction(conn, j.dryRun, func(tx *gorm.DB) error {
		user, err := stageguard.ResolveAccount(tx, stageguard.RoleUser)
		if err != nil {
			return err
		}
		admin, err := stageguard.ResolveAccount(tx, stageguard.RoleAdmin)
		if err != nil {
			return err
		}
		s := &seeder{tx: tx, dryRun: j.dryRun, out: out, in: j.in, user: user, admin: admin, loc: loc, now: now}
		mode := "CONFIRMED"
		if j.dryRun {
			mode = "DRY RUN (read-only transaction; add --confirm to write)"
		}
		scope := "instance " + string(j.in)
		if j.all {
			scope = "every instance"
		}
		s.printf("%s %s, %s\n", j.command, scope, mode)
		describeAccount(s, stageguard.RoleUser, user)
		describeAccount(s, stageguard.RoleAdmin, admin)
		return s.runJob(j)
	})
}

func describeAccount(s *seeder, role string, u *authm.User) {
	acct, _ := stageguard.AccountFor(role)
	s.printf("Account: role=%s id=%d tag=%s@\n", role, u.ID, acct.Tag)
}

func (s *seeder) runJob(j job) error {
	var in *instance
	if !j.all {
		in = &j.in
	}
	before, err := s.ownedRows(in)
	if err != nil {
		return err
	}
	counts, err := countTables(s.tx, before, s.testUsers())
	if err != nil {
		return err
	}
	s.printCounts("Before:", counts)

	// A clean's after-counts are of the ids it deleted, so each in-scope count
	// of 0 shows exactly those rows went.
	after := before
	if j.scenario != nil {
		if err := j.scenario.apply(s); err != nil {
			return err
		}
		if after, err = s.ownedRows(in); err != nil {
			return err
		}
	} else if err := s.clean(before); err != nil {
		return err
	}

	if s.dryRun {
		s.printf("After: unchanged, dry run.\n")
	} else {
		if counts, err = countTables(s.tx, after, s.testUsers()); err != nil {
			return err
		}
		s.printCounts("After:", counts)
	}
	if s.changes == 0 {
		s.printf("No changes: the %s is already in the state asked for.\n", j.command)
	} else if s.dryRun {
		s.printf("%d changes planned, none written.\n", s.changes)
	} else {
		s.printf("%d changes written.\n", s.changes)
	}
	return nil
}
