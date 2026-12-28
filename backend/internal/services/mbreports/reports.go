// Package mbreports runs our dry-run programs from a local copy of the
// MusicBrainz export against the production database, read-only, and keeps what
// they print as one report per export. It applies nothing: every session is
// read-only and --confirm is refused.
package mbreports

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// program is a command of this backend that prints a dry run.
type program struct {
	// name is its directory in cmd/.
	name string
	args func(in inputs) []string
}

// inputs are what a program's arguments can be made from.
type inputs struct {
	// dump is the directory of the copy.
	dump string
	// file is a path beside the report that no file has yet, for a program that
	// writes its result to one. The file stays there as the program wrote it.
	file string
}

// programs are the dry runs of a report. They succeed or fail together: when
// one fails there is no report, and the next run starts them all again. One
// added here first runs for the next export that has no report.
var programs = []program{
	{name: "backfill-artist-member-edges", args: func(in inputs) []string { return []string{"--dump", in.dump} }},
}

const (
	buildTimeout   = 15 * time.Minute
	programTimeout = time.Hour
	// errorLines is how many of the last lines a failed program printed are
	// kept in its error.
	errorLines = 15
)

// command is one child process.
type command struct {
	dir  string
	args []string
	// env replaces the environment; nil passes on this process's own.
	env []string
}

type runner func(ctx context.Context, c command) (stdout, stderr []byte, err error)

func runCommand(ctx context.Context, c command) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, c.args[0], c.args[1:]...)
	var stdout, stderr bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = c.dir, c.env, &stdout, &stderr
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return stdout.Bytes(), stderr.Bytes(), err
}

// Reports runs the dry runs.
type Reports struct {
	// Source is the backend directory the programs are built from.
	Source string
	// LinkedDir is the checkout that the Railway CLI is linked in.
	LinkedDir string
	// WorkDir is a directory of the job's own. The programs are built in its
	// bin and run in its empty.
	WorkDir string
	// Out is where the reports go.
	Out string

	programs []program
	run      runner
}

// New returns Reports that start real programs.
func New(source, linkedDir, workDir, out string) *Reports {
	return &Reports{Source: source, LinkedDir: linkedDir, WorkDir: workDir, Out: out, programs: programs, run: runCommand}
}

// Path is the report of an export.
func (r *Reports) Path(export string) string {
	return filepath.Join(r.Out, "musicbrainz-reports-"+export+".md")
}

// Run writes the report of the copy in the directory dump, unless there is one.
// It writes a whole report or none, so that a failed one is made by the next
// run.
func (r *Reports) Run(ctx context.Context, dump, export string, now time.Time) error {
	if _, err := os.Lstat(r.Path(export)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	bin, empty := filepath.Join(r.WorkDir, "bin"), filepath.Join(r.WorkDir, "empty")
	for _, dir := range []string{bin, empty} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	// Built before the address is read, so that no build ever has it.
	for _, p := range r.programs {
		if err := r.build(ctx, p, bin); err != nil {
			return err
		}
	}
	db, err := readProduction(ctx, r.run, r.LinkedDir)
	if err != nil {
		return err
	}
	var report strings.Builder
	fmt.Fprintf(&report, "# MusicBrainz dry runs, export %s\n\nRun on %s against the production database, read-only. Nothing was applied.\n",
		export, now.UTC().Format(time.RFC3339))
	for _, p := range r.programs {
		args := p.args(inputs{dump: dump, file: filepath.Join(r.Out,
			fmt.Sprintf("musicbrainz-%s-%s-%s", p.name, export, now.UTC().Format("20060102T150405Z")))})
		if err := refuseConfirm(args); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		runCtx, cancel := context.WithTimeout(ctx, programTimeout)
		stdout, stderr, err := r.run(runCtx, command{
			dir: empty, args: append([]string{filepath.Join(bin, p.name)}, args...), env: db.environment(empty),
		})
		cancel()
		if err != nil {
			return fmt.Errorf("%s: %w\n%s", p.name, err, lastLines(db.clean(stderr)))
		}
		fmt.Fprintf(&report, "\n## %s\n\n%s\n%s\n", p.name, indent(db.clean(stdout)), indent(db.clean(stderr)))
	}
	return writeNew(r.Path(export), report.String())
}

func (r *Reports) build(ctx context.Context, p program, bin string) error {
	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	_, stderr, err := r.run(ctx, command{dir: r.Source, args: []string{"go", "build", "-o", filepath.Join(bin, p.name), "./cmd/" + p.name}})
	if err != nil {
		return fmt.Errorf("build %s: %w\n%s", p.name, err, lastLines(production{}.clean(stderr)))
	}
	return nil
}

// refuseConfirm keeps out the one flag that makes a dry run write.
func refuseConfirm(args []string) error {
	for _, arg := range args {
		if name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "="); strings.HasPrefix(arg, "-") && name == "confirm" {
			return errors.New("--confirm is refused: only dry runs are run here")
		}
	}
	return nil
}

func lastLines(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[max(0, len(lines)-errorLines):], "\n")
}

// indent makes text a code block that nothing in it can end.
func indent(text string) string {
	if text = strings.TrimRight(text, "\n"); text == "" {
		return ""
	}
	return "    " + strings.ReplaceAll(text, "\n", "\n    ") + "\n"
}

// writeNew writes a file that appears whole.
func writeNew(path, content string) error {
	fresh := path + ".new"
	if err := os.WriteFile(fresh, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(fresh, path)
}
