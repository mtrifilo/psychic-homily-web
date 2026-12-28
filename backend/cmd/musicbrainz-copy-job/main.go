// Command musicbrainz-copy-job runs cmd/refresh-musicbrainz-copy's work on a
// schedule on this Mac, and can make our dry-run reports from each new copy.
//
// Usage, from the backend directory of a checkout at origin/main:
//
//	go run ./cmd/musicbrainz-copy-job install [--at 13:00] [--reports] [--repo DIR] [--out DIR]
//	go run ./cmd/musicbrainz-copy-job status
//	go run ./cmd/musicbrainz-copy-job uninstall
//
// Install again after a change to mbjob/starter.sh or to another main checkout.
//
// install loads a launchd entry that starts the job once a day. A run ends at
// once unless the newest good copy is 14 days old. Each run uses the code of
// the latest origin/main. --repo is the main checkout; the default is the one
// this checkout belongs to. --out is where the log and the reports go; the
// default is docs/research in the main checkout.
//
// --reports is off by default. With it the job reads the production database
// with nobody there: the dry-run programs that package mbreports names, in
// read-only sessions, once for each new copy. The Railway CLI must be logged in
// and linked in the main checkout. Without it the job uses no credential.
//
// uninstall removes what install wrote and the job's worktree. It keeps the
// copy (about 8 GB, in ~/Library/Application
// Support/psychic-homily-musicbrainz-copy), the log and the reports.
//
// run is for the launchd entry. Package mbjob says what it logs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"psychic-homily-backend/internal/services/mbjob"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("say install, status or uninstall")
	}
	if err := command(os.Args[1], os.Args[2:]); err != nil {
		log.Fatal(err)
	}
}

func command(name string, args []string) error {
	flags := flag.NewFlagSet(name, flag.ExitOnError)
	parse := func() error {
		// flag.ExitOnError returns no error.
		_ = flags.Parse(args)
		if flags.NArg() > 0 {
			return fmt.Errorf("unexpected argument %q", flags.Arg(0))
		}
		return nil
	}
	if name == "run" {
		o := runFlags(flags)
		if err := parse(); err != nil {
			return err
		}
		return run(*o)
	}

	schedule, err := mbjob.NewSchedule()
	if err != nil {
		return err
	}
	switch name {
	case "install":
		at := flags.String("at", "13:00", "The local time of day, HH:MM")
		reports := flags.Bool("reports", false, "Also make the dry-run reports, which reads the production database unattended")
		repo := flags.String("repo", "", "The main checkout (default: the one this checkout belongs to)")
		out := flags.String("out", "", "Where the log and the reports go (default: docs/research in the main checkout)")
		if err := parse(); err != nil {
			return err
		}
		if *repo == "" {
			if *repo, err = mainCheckout(); err != nil {
				return err
			}
		}
		if *out == "" {
			*out = filepath.Join(*repo, "docs", "research")
		}
		if err := schedule.Install(mbjob.Options{Repo: *repo, Out: *out, At: *at, Reports: *reports}); err != nil {
			return err
		}
		fmt.Println(schedule.Status())
	case "status":
		if err := parse(); err != nil {
			return err
		}
		fmt.Println(schedule.Status())
	case "uninstall":
		if err := parse(); err != nil {
			return err
		}
		if err := schedule.Uninstall(); err != nil {
			return err
		}
		fmt.Println("removed; the copy, the log and the reports were kept")
	default:
		return fmt.Errorf("unknown command %q; say install, status or uninstall", name)
	}
	return nil
}

type runOptions struct {
	job, repo, out, commit string
	reports                bool
}

// runFlags defines the flags of run. They are frozen: starters installed long
// ago pass them (see mbjob/starter.sh).
func runFlags(flags *flag.FlagSet) *runOptions {
	var o runOptions
	flags.StringVar(&o.job, "job", "", "The job's folder")
	flags.StringVar(&o.repo, "repo", "", "The main checkout")
	flags.StringVar(&o.out, "out", "", "Where the log and the reports go")
	flags.StringVar(&o.commit, "commit", "-", "The commit this was built from")
	flags.BoolVar(&o.reports, "reports", false, "Make reports from production")
	return &o
}

func run(o runOptions) error {
	if !filepath.IsAbs(o.job) || !filepath.IsAbs(o.repo) || !filepath.IsAbs(o.out) {
		return errors.New("run is for the launchd entry; use install")
	}
	job, err := mbjob.New(o.job, o.repo, o.out, o.commit, o.reports, log.Printf)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if !job.Run(ctx) {
		return errors.New("the run failed; the log says why")
	}
	return nil
}

func mainCheckout() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return "", fmt.Errorf("find the main checkout (or pass --repo): %w", err)
	}
	return filepath.Dir(strings.TrimSpace(string(out))), nil
}
