package main

import (
	"flag"
	"slices"
	"strings"
	"testing"
)

func TestParse_FlagsAnywhere(t *testing.T) {
	for _, args := range [][]string{{"--alone", "12", "--after", "3,4"}, {"12", "--after=3,4", "--alone"}} {
		flags := flag.NewFlagSet("ready", flag.ContinueOnError)
		alone, after := flags.Bool("alone", false, ""), flags.String("after", "", "")
		words, err := parse(flags, args)
		if err != nil || !slices.Equal(words, []string{"12"}) || !*alone || *after != "3,4" {
			t.Errorf("%q: %q, %v, %q, %v", args, words, *alone, *after, err)
		}
	}
}

// Each of these ends before anything is read or written.
func TestCommand_Refuses(t *testing.T) {
	for _, args := range [][]string{nil, {"merge"}, {"ready"}, {"ready", "x"}, {"ready", "-1"}, {"ready", "1", "2"}, {"not-ready"}, {"status", "now"}, {"run", "--fast"}, {"hold", "--by"}, {"not-ready", "1", "--owner-approved"}} {
		if err := command(t.Context(), args); err == nil {
			t.Errorf("%q was accepted", args)
		}
	}
}

func TestNumber(t *testing.T) {
	if n, err := number("#12"); n != 12 || err != nil {
		t.Errorf("%d, %v", n, err)
	}
	if !strings.Contains(usage, "hold --by") {
		t.Error("the usage does not name the switch")
	}
}
