package mergequeue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	gitLimit       = 5 * time.Minute
	migrationsPath = "backend/db/migrations"
)

var stampedMigration = regexp.MustCompile(`^([0-9]{14})_`)

// errMoved says that a pull request got a new head between two reads.
var errMoved = errors.New("a pull request moved while it was read")

// Git reads history in a checkout. It writes objects and nothing else: no ref,
// no FETCH_HEAD, which other sessions share, and no work tree.
type Git struct{ dir string }

func (g Git) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
	cmd.Dir = g.dir
	cmd.WaitDelay = time.Second
	return cmd
}

func (g Git) out(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitLimit)
	defer cancel()
	cmd := g.command(ctx, args...)
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, cut(clean(problem.String()), 300))
	}
	return out.String(), nil
}

// Change is what a pull request holds that main does not.
type Change struct {
	// Commits has each commit twice: by its hash, and by the hash of its patch,
	// which survives a rebase.
	Commits map[string]bool
	// Named are those of them whose subject begins with the ticket that the
	// pull request's branch is named after.
	Named map[string]bool
	// Stamps are the timestamps of the migrations it adds.
	Stamps []string
}

// History is what the open pull requests hold, against one commit of main.
type History struct {
	Main string
	// NewestStamp is the timestamp of main's newest migration.
	NewestStamp string
	Changes     map[int]Change
}

// Read fetches main and the heads of the open pull requests, and compares them.
// It passes over those from forks: anyone can open one, on any commit and with
// any diff, so one must never hold up another.
func (g Git) Read(ctx context.Context, open []PR) (History, error) {
	h := History{Changes: map[int]Change{}}
	listed, err := g.out(ctx, "ls-remote", "origin", "refs/heads/main")
	if err != nil {
		return h, err
	}
	if h.Main, _, _ = strings.Cut(listed, "\t"); h.Main == "" {
		return h, errors.New("could not read main from origin")
	}
	refs := []string{"refs/heads/main"}
	for _, p := range open {
		if !p.Fork {
			refs = append(refs, fmt.Sprintf("refs/pull/%d/head", p.Number))
		}
	}
	// Without the empty refmap git moves refs/remotes/origin/main as well, and
	// fails when another session does so at the same moment.
	if _, err := g.out(ctx, append([]string{"fetch", "-q", "--no-tags", "--no-write-fetch-head", "--refmap=", "origin"}, refs...)...); err != nil {
		return h, err
	}
	inMain, err := g.out(ctx, "ls-tree", "-r", "--name-only", h.Main, "--", migrationsPath)
	if err != nil {
		return h, errors.Join(errMoved, err)
	}
	if stamps := stampsOf(inMain); len(stamps) > 0 {
		h.NewestStamp = slices.Max(stamps)
	}
	for _, p := range open {
		if p.Fork {
			continue
		}
		if h.Changes[p.Number], err = g.change(ctx, h.Main, p, inMain); err != nil {
			return h, fmt.Errorf("#%d: %w", p.Number, err)
		}
	}
	return h, nil
}

var ticket = regexp.MustCompile(`(?i)^[a-z]+-[0-9]+\b`)

func (g Git) change(ctx context.Context, main string, p PR, inMain string) (Change, error) {
	head := p.Head
	if _, err := g.out(ctx, "cat-file", "-e", head+"^{commit}"); err != nil {
		return Change{}, errors.Join(errMoved, err)
	}
	commits, err := g.out(ctx, "log", "--format=%H %s", main+".."+head)
	if err != nil {
		return Change{}, err
	}
	c := Change{Commits: map[string]bool{}, Named: map[string]bool{}}
	own := ticket.FindString(p.Branch)
	for line := range strings.Lines(commits) {
		hash, subject, _ := strings.Cut(strings.TrimSpace(line), " ")
		c.Commits[hash] = true
		if own != "" && strings.EqualFold(ticket.FindString(subject), own) {
			c.Named[hash] = true
		}
	}
	patches, err := g.patches(ctx, main, head)
	if err != nil {
		return Change{}, err
	}
	for hash, patch := range patches {
		c.Commits["patch "+patch] = true
		if c.Named[hash] {
			c.Named["patch "+patch] = true
		}
	}
	// The three dots leave out what main added since the branch began.
	added, err := g.out(ctx, "diff", "--name-only", "--no-renames", "--diff-filter=A", main+"..."+head, "--", migrationsPath)
	if err != nil {
		return Change{}, err
	}
	// But they still list a file that main got since from a rebased copy of the
	// same commit.
	have := strings.Fields(inMain)
	c.Stamps = stampsOf(strings.Join(slices.DeleteFunc(strings.Fields(added), func(file string) bool { return slices.Contains(have, file) }), "\n"))
	return c, nil
}

// patches are the patch ids of the commits by their hashes, merges left out.
func (g Git) patches(ctx context.Context, main, head string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitLimit)
	defer cancel()
	log := g.command(ctx, "log", "-p", "--no-merges", "--no-color", "--no-ext-diff", "--no-textconv", main+".."+head)
	ids := g.command(ctx, "patch-id", "--stable")
	pipe, err := log.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	ids.Stdin, ids.Stdout = pipe, &out
	if err := log.Start(); err != nil {
		return nil, err
	}
	idsErr := ids.Run()
	if err := errors.Join(idsErr, log.Wait()); err != nil {
		return nil, fmt.Errorf("git patch-id: %w", err)
	}
	patches := map[string]string{}
	for line := range strings.Lines(out.String()) {
		patch, hash, _ := strings.Cut(strings.TrimSpace(line), " ")
		patches[hash] = patch
	}
	return patches, nil
}

// stampsOf are the timestamps in a list of migration files, each once, oldest
// first.
func stampsOf(files string) []string {
	var stamps []string
	for _, file := range strings.Fields(files) {
		if m := stampedMigration.FindStringSubmatch(path.Base(file)); m != nil {
			stamps = append(stamps, m[1])
		}
	}
	slices.Sort(stamps)
	return slices.Compact(stamps)
}
