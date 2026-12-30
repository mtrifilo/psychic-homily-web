// Package mergequeue merges every pull request that is marked ready, in
// batches, without a person starting it.
//
// It decides what goes in, in which order, and what to do when a batch fails.
// The merging itself is scripts/merge-batch.sh, which checks each pull request
// again and holds this machine's merge lock; nothing here merges in any other
// way.
//
// It works on one Mac only. merge-batch.sh needs lockf, which only macOS has,
// and its lock, like the stop switch and the lock of a run, is a file on this
// machine. A queue or a merge-batch.sh on a second machine would see none of
// them, so the job must be installed on one machine, and whoever merges from
// another must stop it first.
//
// Pull request titles, branch names, check names and status descriptions are
// text anyone can influence. They reach other programs only as separate
// arguments or on standard input, and the terminal only through clean.
package mergequeue

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// MarkContext names the commit status that says whether a pull request is
// ready. It sits on the head commit, so a push leaves it behind.
//
// Its state is always success, also for a mark that was taken back: a pending
// one would keep "gh pr checks --watch" waiting for ever, and a failed one
// would read as a failed check. The description alone tells the two apart.
const MarkContext = "merge-queue/ready"

// maxDescription is GitHub's limit for a status description, in characters.
const maxDescription = 140

const notReadyPrefix = "not ready: "

// Mark is what a ready mark asks for.
type Mark struct {
	// Alone keeps the pull request out of a batch with others.
	Alone bool
	// After lists the pull requests that must be in main first, or go in
	// before it in the same batch.
	After []int
}

var markForm = regexp.MustCompile(`^ready(, alone)?(?:, after((?: #[1-9][0-9]{0,8})+))?$`)

// Description is the status description that ParseMark reads back.
func (m Mark) Description() (string, error) {
	text := "ready"
	if m.Alone {
		text += ", alone"
	}
	if len(m.After) > 0 {
		text += ", after"
		for _, n := range m.After {
			text += fmt.Sprintf(" #%d", n)
		}
	}
	if len(text) > maxDescription {
		return "", errors.New("too many pull requests after --after: they do not fit in a commit status")
	}
	if _, ok := ParseMark(text); !ok {
		return "", errors.New("--after takes pull request numbers")
	}
	return text, nil
}

// ParseMark reads a description. Any text that Description does not write is
// not a mark.
func ParseMark(description string) (Mark, bool) {
	parts := markForm.FindStringSubmatch(description)
	if parts == nil {
		return Mark{}, false
	}
	m := Mark{Alone: parts[1] != ""}
	for _, field := range strings.Fields(parts[2]) {
		// The pattern leaves nothing that is not a small number.
		n, _ := strconv.Atoi(field[1:])
		if !slices.Contains(m.After, n) {
			m.After = append(m.After, n)
		}
	}
	return m, true
}

func notReadyDescription(reason string) string {
	return cut(notReadyPrefix+clean(reason), maxDescription)
}

// clean drops what could move the cursor, reorder or hide text, or start a new
// line of a log.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, text)
}

func cut(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-3]) + "..."
	}
	return text
}

func numbers(prs []int) string {
	texts := make([]string, len(prs))
	for i, n := range prs {
		texts[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(texts, " ")
}
