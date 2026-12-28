package main

import (
	"flag"
	"io"
	"testing"
)

// These are the arguments that installed starters pass. They may be added to,
// never renamed or removed: see mbjob/starter.sh.
func TestRunFlags_AreFrozen(t *testing.T) {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	o := runFlags(flags)
	args := []string{"--job", "/job", "--repo", "/repo", "--out", "/out", "--commit", "0123456789ab", "--reports"}
	if err := flags.Parse(args); err != nil {
		t.Fatal(err)
	}
	if want := (runOptions{job: "/job", repo: "/repo", out: "/out", commit: "0123456789ab", reports: true}); *o != want || flags.NArg() != 0 {
		t.Errorf("read as %+v, want %+v", *o, want)
	}
}
