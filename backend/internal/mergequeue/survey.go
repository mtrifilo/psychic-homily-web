package mergequeue

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// checksLimit is how long after its mark a pull request may wait for its own
// checks and still hold back others behind it.
const checksLimit = 2 * time.Hour

// batchBranch is how merge-batch.sh names the branch of a batch.
var batchBranch = regexp.MustCompile(`^batch/[0-9]{8}-[0-9]{6}$`)

// survey is everything a decision rests on, read at one time.
type survey struct {
	snap    Snapshot
	main    Verdict
	plan    Plan
	history History
}

func (s survey) pr(n int) (PR, bool) {
	i := slices.IndexFunc(s.snap.Open, func(p PR) bool { return p.Number == n })
	if i < 0 {
		return PR{}, false
	}
	return s.snap.Open[i], true
}

// survey reads GitHub and git. With nothing ready it costs two calls to
// GitHub: the open pull requests, and main's CI runs. Otherwise it costs one
// more, and one for each ready pull request.
//
// extra holds obstacles that only the caller knows, by Member.key.
func (q *Queue) survey(ctx context.Context, extra map[string]Obstacle) (survey, error) {
	var s survey
	var err error
	if s.main, err = q.github.Main(ctx); err != nil {
		return s, err
	}
	for range 3 {
		if s.snap, err = q.github.Snapshot(ctx); err != nil {
			return s, err
		}
		if len(s.snap.ready()) == 0 {
			return s, nil
		}
		if s.history, err = q.git.Read(ctx, s.snap.Open); err == nil {
			break
		}
		if !errors.Is(err, errMoved) {
			return s, err
		}
	}
	if err != nil {
		return s, err
	}
	candidates, elsewhere, err := q.candidates(ctx, s, extra)
	if err != nil {
		return s, err
	}
	s.plan = MakePlan(candidates, elsewhere, s.history.NewestStamp)
	return s, nil
}

func (q *Queue) candidates(ctx context.Context, s survey, extra map[string]Obstacle) ([]Candidate, map[int]string, error) {
	var wanted []int
	for _, p := range s.snap.ready() {
		wanted = append(wanted, p.Number)
		for _, n := range p.Mark.After {
			if _, open := s.pr(n); !open {
				wanted = append(wanted, n)
			}
		}
	}
	slices.Sort(wanted)
	read, err := q.github.Pulls(ctx, slices.Compact(wanted))
	if err != nil {
		return nil, nil, err
	}
	elsewhere := map[int]string{}
	for n, p := range read {
		if p.State == "MERGED" && p.Base != "main" {
			elsewhere[n] = mergedElsewhere
		} else if p.State != "OPEN" {
			elsewhere[n] = p.State
		}
	}
	var candidates []Candidate
	for _, p := range s.snap.Open {
		// A batch that a killed run left open holds commits of its members.
		if !p.Fork && batchBranch.MatchString(p.Branch) {
			continue
		}
		c := Candidate{PR: p, Change: s.history.Changes[p.Number]}
		if p.Mark != nil {
			p.Body = read[p.Number].Body
			if c.Own, err = q.obstacle(ctx, p, s.snap, extra); err != nil {
				return nil, nil, err
			}
		}
		candidates = append(candidates, c)
	}
	return candidates, elsewhere, nil
}

// obstacle is what stands in a marked pull request's own way.
func (q *Queue) obstacle(ctx context.Context, p PR, snap Snapshot, extra map[string]Obstacle) (*Obstacle, error) {
	if text := lastingProblem(p); text != "" {
		return &Obstacle{Text: text, Tell: "lasting"}, nil
	}
	if o, ok := extra[p.member().key()]; ok {
		return &o, nil
	}
	checks, err := q.github.Checks(ctx, p.Number)
	if err != nil {
		return nil, err
	}
	failed, missing := checkProblems(checks, snap.Required)
	switch {
	case len(failed) > 0:
		return &Obstacle{Text: "failed checks: " + strings.Join(failed, ", ") + snap.strangers(p.Head), Tell: "failed"}, nil
	case len(missing) > 0 && q.now().Sub(p.MarkedAt) > checksLimit:
		return &Obstacle{Text: "still no result, long after it was marked, for: " + strings.Join(missing, ", "), Tell: "late"}, nil
	case len(missing) > 0:
		return &Obstacle{Text: "waiting for checks: " + strings.Join(missing, ", "), Passes: true}, nil
	}
	return nil, nil
}

// strangers names the pull requests from forks that have this commit as their
// head, or is empty. Checks belong to a commit, so what fails on one of those,
// such as a deployment that a fork may not make, also shows here.
func (s Snapshot) strangers(head string) string {
	var found []int
	for _, p := range s.Open {
		if p.Fork && p.Head == head {
			found = append(found, p.Number)
		}
	}
	if len(found) == 0 {
		return ""
	}
	return " (the same commit is the head of " + numbers(found) + " from a fork, whose checks count for both)"
}
