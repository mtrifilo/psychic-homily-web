package main

import (
	"flag"
	"os"
	"path/filepath"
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

// Everything but the pull request itself fails in this gh, so nothing is marked.
func TestCommand_ReadyHandsItsFlagsOn(t *testing.T) {
	bin, head := t.TempDir(), strings.Repeat("ab12", 10)
	for name, text := range map[string]string{
		"gh": "#!/bin/sh\n[ \"$1 $2\" = \"api graphql\" ] && exec cat \"${0%/*}/answer\"\necho \"no $1 $2 here\" >&2\nexit 1\n",
		"answer": `{"data":{"repository":{"owner":{"login":"o"},"p7":{"number":7,"state":"OPEN","title":"Do not merge",` +
			`"body":"## Adversarial review","baseRefName":"main","headRefOid":"` + head + `"}}}}`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		args []string
		why  string
	}{
		{[]string{"ready", "7"}, "pass --head"},
		{[]string{"ready", "7", "--head", head}, "pass --owner-approved only after"},
		{[]string{"ready", "7", "--head", head, "--owner-approved"}, "no pr checks here"},
	} {
		if err := command(t.Context(), tc.args); err == nil || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("%q: %v, want %q", tc.args, err, tc.why)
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
