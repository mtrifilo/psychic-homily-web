// Command merge-queue marks pull requests ready and merges the ready ones in
// batches, through scripts/merge-batch.sh. scripts/merge-queue.sh runs it from
// any directory of a checkout.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"psychic-homily-backend/internal/mergequeue"
)

const usage = `usage: scripts/merge-queue.sh <command>

  ready <pr> --head <sha> [--after <pr>,...] [--before <pr>,...] [--alone]
        [--owner-approved]
      Mark the pull request ready at the commit you reviewed, given by at least
      the first 7 characters of its sha. It must be the pull request's head. The
      queue merges it once its checks pass. A push takes the mark away.
      --after names pull requests that must go in before it; one whose commits
      it carries is found without that. --before names later ones that are built
      on it, which is asked for when shared commits do not show whose they are.
      --alone gives it a batch of its own.
      A title or text that says it needs the owner's yes is refused; the error
      quotes the words. Pass --owner-approved only after the owner has said yes
      to this pull request, or remove the line if it is out of date.
  not-ready <pr> [<reason>]
      Take the mark back.
  status
      What goes in next, what waits and why, the stop switch, main's verdict.
  hold --by <who> --reason <text>
      Stop the queue. Returns when nothing is being merged by it any more.
  resume --by <who>
      Let it go on. <who> must be the one who set the hold.
  run
      One run of the queue, for the scheduled job. By hand, use
      scripts/merge-batch.sh.
  install, uninstall
      The scheduled job of this Mac: a run every 10 minutes, with the code of
      origin/main. Install again after a change to its starter.sh.

The queue, its lock and the stop switch are this Mac's alone. Install the job on
one machine only.
`

// usageError is the help text, for a command that cannot be read.
type usageError struct{}

func (usageError) Error() string { return strings.TrimSpace(usage) }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	err := command(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func command(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError{}
	}
	name, args := args[0], args[1:]
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.Usage = func() {}
	var after, before, head, by, reason string
	var alone, ownerApproved bool
	switch name {
	case "ready":
		flags.StringVar(&after, "after", "", "")
		flags.StringVar(&before, "before", "", "")
		flags.StringVar(&head, "head", "", "")
		flags.BoolVar(&alone, "alone", false, "")
		flags.BoolVar(&ownerApproved, "owner-approved", false, "")
	case "hold":
		flags.StringVar(&by, "by", "", "")
		flags.StringVar(&reason, "reason", "", "")
	case "resume":
		flags.StringVar(&by, "by", "", "")
	case "not-ready", "status", "run", "install", "uninstall":
	default:
		return usageError{}
	}
	words, err := parse(flags, args)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, usage)
	}
	var pr int
	switch name {
	case "ready", "not-ready":
		if len(words) == 0 {
			return usageError{}
		}
		if pr, err = number(words[0]); err != nil {
			return err
		}
		words = words[1:]
	}
	if len(words) > 0 && name != "not-ready" {
		return fmt.Errorf("unexpected argument %q\n%s", words[0], usage)
	}

	repo, err := checkout()
	if err != nil {
		return err
	}
	q, err := mergequeue.New(repo, os.Stdout)
	if err != nil {
		return err
	}
	schedule, err := q.Schedule()
	if err != nil {
		return err
	}
	switch name {
	case "ready":
		mark := mergequeue.Mark{Alone: alone}
		if mark.After, err = list(after); err != nil {
			return err
		}
		if mark.Before, err = list(before); err != nil {
			return err
		}
		return q.Ready(ctx, pr, mark, head, ownerApproved)
	case "not-ready":
		text := strings.Join(words, " ")
		if text == "" {
			text = "taken back"
		}
		return q.NotReady(ctx, pr, text)
	case "status":
		fmt.Println("job:     ", schedule.Status())
		return q.Status(ctx)
	case "install":
		main, err := mainCheckout()
		if err != nil {
			return err
		}
		if err := schedule.Install(main); err != nil {
			return err
		}
		fmt.Println("job:     ", schedule.Status())
		return nil
	case "uninstall":
		if err := schedule.Uninstall(); err != nil {
			return err
		}
		fmt.Println("job:     ", schedule.Status())
		return nil
	case "hold":
		return q.SetHold(ctx, by, reason)
	case "resume":
		return q.Resume(by)
	default:
		return q.Run(ctx)
	}
}

// parse takes flags before, between and after the other words.
func parse(flags *flag.FlagSet, args []string) (words []string, err error) {
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return words, nil
		}
		words = append(words, flags.Arg(0))
		args = flags.Args()[1:]
	}
}

func list(text string) ([]int, error) {
	var found []int
	for _, field := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := number(field)
		if err != nil {
			return nil, err
		}
		found = append(found, n)
	}
	return found, nil
}

func number(text string) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(text, "#"))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%q is not a pull request number", text)
	}
	return n, nil
}

func checkout() (string, error) { return revParse("--show-toplevel") }

func mainCheckout() (string, error) {
	common, err := revParse("--path-format=absolute", "--git-common-dir")
	return filepath.Dir(common), err
}

func revParse(args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"rev-parse"}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("run this in a checkout: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
