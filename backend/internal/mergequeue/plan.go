package mergequeue

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Obstacle is why a marked pull request cannot go in now.
type Obstacle struct {
	Text string
	// Passes says that it ends without anyone doing something: checks that
	// run, or another marked pull request that goes first.
	Passes bool
	// Tell names the kind of an obstacle that a person must hear of once.
	Tell string
}

// Candidate is an open pull request with what is known about it.
type Candidate struct {
	PR
	Change
	// Own is what stands in its own way, nil when nothing does.
	Own *Obstacle
}

// Notice is something a person must hear once. Two notices with one key are
// the same.
type Notice struct{ Key, Text string }

// Fault is a pull request that loses its mark, and the reason.
type Fault struct {
	PR     int
	Reason string
}

// Plan says what goes in now, and why the rest does not.
type Plan struct {
	// Order holds every pull request that can go in now, in a valid order;
	// Batch is the part of it that goes in together next.
	Order, Batch []int
	// Before lists, for each one in Order, those in Order that it must follow.
	Before map[int][]int
	// Needs lists, for each one in Order, what it cannot go in without.
	Needs  map[int][]int
	Waits  map[int]Obstacle
	Faults []Fault
	// Notices are for a person; Behind is only for the status.
	Notices []Notice
	Behind  []string
}

// Without says whether anything could go in if the given one did not.
func (p Plan) Without(one int) bool {
	out := []int{one}
	for _, n := range p.Order {
		if slices.ContainsFunc(p.Needs[n], func(first int) bool { return slices.Contains(out, first) }) {
			out = append(out, n)
		}
	}
	return len(p.Order) > len(out)
}

type planner struct {
	open      map[int]*Candidate
	elsewhere map[int]string
	parents   map[int][]int
	// rest are the commits of each that no parent explains.
	rest    map[int]map[string]bool
	settled map[int]bool
	waits   map[int]*Obstacle
	notices []Notice
}

// mergedElsewhere is the state of a pull request that was merged into another
// branch than main.
const mergedElsewhere = "MERGED ELSEWHERE"

// MakePlan orders the marked pull requests. elsewhere gives the state of each
// named pull request that is not open, with no entry for one that does not
// exist; newest is the timestamp of main's newest migration.
//
// A pull request goes after the open ones whose commits it carries and after
// those its mark names. It waits when one of those cannot go in. Among the
// rest, one with an older migration goes before one with a newer migration;
// otherwise the lowest number goes first.
func MakePlan(open []Candidate, elsewhere map[int]string, newest string) Plan {
	p := planner{open: map[int]*Candidate{}, elsewhere: elsewhere, parents: map[int][]int{}, rest: map[int]map[string]bool{}, settled: map[int]bool{}, waits: map[int]*Obstacle{}}
	for i := range open {
		p.open[open[i].Number] = &open[i]
	}
	all := slices.Sorted(maps.Keys(p.open))
	stamps := map[int][]string{}
	for _, n := range all {
		p.parents[n] = p.parentsOf(n, all)
		stamps[n] = slices.DeleteFunc(slices.Clone(p.open[n].Stamps), func(stamp string) bool {
			return slices.ContainsFunc(p.parents[n], func(parent int) bool { return slices.Contains(p.open[parent].Stamps, stamp) })
		})
	}
	plan := Plan{Before: map[int][]int{}, Needs: map[int][]int{}, Waits: map[int]Obstacle{}}
	var marked []int
	for _, n := range all {
		c := p.open[n]
		if c.Mark == nil {
			continue
		}
		marked = append(marked, n)
		if len(stamps[n]) > 0 && stamps[n][0] <= newest && (c.Own == nil || c.Own.Passes) {
			reason := fmt.Sprintf("its migration %s is not newer than main's newest, %s, so no database would run it; give it a new timestamp", stamps[n][0], newest)
			plan.Faults = append(plan.Faults, Fault{PR: n, Reason: reason})
			c.Own = &Obstacle{Text: reason}
		}
	}
	var order []int
	var before map[int][]int
	for again := true; again; {
		again = false
		p.settled, p.waits, p.notices = map[int]bool{}, map[int]*Obstacle{}, nil
		for _, n := range marked {
			p.settle(n, nil)
		}
		var going []int
		for _, n := range marked {
			if o := p.waits[n]; o == nil || o.Passes {
				going = append(going, n)
			}
		}
		before = p.edges(going, stamps)
		order = sorted(going, before)
		for _, n := range order {
			for _, first := range before[n] {
				if o := p.waits[first]; o != nil && p.waits[n] == nil {
					p.waits[n] = &Obstacle{Passes: true, Text: cut(fmt.Sprintf("#%d goes first and still waits: %s", first, o.Text), 300)}
				}
			}
		}
		// Whether a later pull request goes in is only known now, and each
		// answer can stop another one. One that is stopped stays so, so this
		// ends.
		for _, n := range marked {
			if p.waits[n] == nil {
				if o := p.sharedWithLater(n, all); o != nil {
					p.open[n].Own, again = o, true
				}
			}
		}
	}
	for _, n := range marked {
		if c := p.open[n]; c.Own != nil && c.Own.Tell != "" {
			p.notices = append(p.notices, Notice{Key: "own:" + c.Own.Tell + ":" + c.member().key(), Text: fmt.Sprintf("#%d is marked ready, but cannot go in: %s", n, c.Own.Text)})
		}
	}
	for _, n := range order {
		if p.waits[n] == nil {
			plan.Order = append(plan.Order, n)
			plan.Before[n], plan.Needs[n] = before[n], p.hard(n)
		}
	}
	for n, o := range p.waits {
		if o != nil {
			plan.Waits[n] = *o
		}
	}
	plan.Batch = p.batch(plan)
	plan.Notices = p.notices
	plan.Behind = behind(all, stamps, plan.Order)
	return plan
}

// parentsOf finds the open pull requests whose commits n carries. When it
// carries another one's head, that one is a parent. When both moved on after
// they shared commits, the one opened first is the parent. Commits that a
// parent explains make no further parent, so two children of one parent are
// not tied to each other. One from a fork is no parent: see Git.Read.
func (p *planner) parentsOf(n int, all []int) []int {
	own := p.open[n]
	rest := maps.Clone(own.Commits)
	var parents []int
	add := func(parent int) {
		parents = append(parents, parent)
		for commit := range p.open[parent].Commits {
			delete(rest, commit)
		}
	}
	for _, other := range all {
		if o := p.open[other]; other != n && !o.Fork && own.Commits[o.Head] && (o.Head != own.Head || other < n) {
			add(other)
		}
	}
	for _, other := range all {
		o := p.open[other]
		if other < n && !slices.Contains(parents, other) && !o.Commits[own.Head] && len(shared(rest, o.Commits)) > 0 {
			add(other)
		}
	}
	p.rest[n] = rest
	slices.Sort(parents)
	return parents
}

func shared(some, others map[string]bool) []string {
	var both []string
	for commit := range some {
		if others[commit] {
			both = append(both, commit)
		}
	}
	return both
}

// sharedWithLater stops n when it holds commits of a pull request that was
// opened later and is not going in. Usually that one is built on n, and n got
// new commits since. But it can be the other way round, and then n would take
// unfinished work into main. n is taken for the owner when one of the commits
// is named after its ticket and not after the other's, or when its mark says so.
func (p *planner) sharedWithLater(n int, all []int) *Obstacle {
	own := p.open[n]
	for _, other := range all {
		o := p.open[other]
		if other <= n || o.Fork || o.Mark != nil && p.waits[other] == nil || o.Commits[own.Head] || slices.Contains(p.parents[n], other) || slices.Contains(own.Mark.Before, other) {
			continue
		}
		both := shared(p.rest[n], o.Commits)
		if len(both) == 0 || slices.ContainsFunc(both, func(commit string) bool { return own.Named[commit] && !o.Named[commit] }) {
			continue
		}
		if o.Mark != nil && p.waits[other].Passes {
			return &Obstacle{Passes: true, Text: fmt.Sprintf("it shares commits with the later #%d, which still waits. If #%d is built on it, mark it with --before %d", other, other, other)}
		}
		return &Obstacle{Tell: fmt.Sprintf("shares:%d", other), Text: fmt.Sprintf("it shares commits with the later #%d, which is not ready to go in. If #%d is built on it, mark it with --before %d", other, other, other)}
	}
	return nil
}

func (p *planner) hard(n int) []int {
	first := slices.Concat(p.parents[n], p.open[n].Mark.After)
	slices.Sort(first)
	return slices.Compact(first)
}

// settle finds what stands in the way of a marked pull request, its own state
// or that of one it must follow. path holds the ones that wait for this answer.
func (p *planner) settle(n int, path []int) *Obstacle {
	if p.settled[n] {
		return p.waits[n]
	}
	if i := slices.Index(path, n); i >= 0 {
		p.cycle(path[i:])
		return p.waits[n]
	}
	path = append(slices.Clone(path), n)
	found := p.open[n].Own
	for _, first := range p.hard(n) {
		o := p.blockedBy(n, first, path)
		if o != nil && (found == nil || found.Passes && !o.Passes) {
			found = o
		}
	}
	// A cycle through n has its answer already.
	if !p.settled[n] {
		p.settled[n], p.waits[n] = true, found
	}
	return p.waits[n]
}

func (p *planner) blockedBy(n, first int, path []int) *Obstacle {
	why := fmt.Sprintf("it must follow #%d", first)
	if slices.Contains(p.parents[n], first) {
		why = fmt.Sprintf("it carries commits of #%d", first)
	}
	c := p.open[first]
	if c == nil {
		switch p.elsewhere[first] {
		case "MERGED":
			return nil
		case mergedElsewhere:
			why += ", which was merged into another branch than main; name the one that brings it to main"
		case "CLOSED":
			why += ", which was closed and not merged"
		default:
			why += ", which does not exist"
		}
		p.notices = append(p.notices, Notice{Key: fmt.Sprintf("gone:%s:%d", p.open[n].member().key(), first), Text: fmt.Sprintf("#%d cannot go in: %s", n, why)})
		return &Obstacle{Text: why}
	}
	if c.Mark == nil {
		return &Obstacle{Text: why + ", which is not marked ready"}
	}
	o := p.settle(first, path)
	if o == nil {
		return nil
	}
	return &Obstacle{Text: cut(why+", which waits: "+o.Text, 300), Passes: o.Passes}
}

func (p *planner) cycle(members []int) {
	// From the lowest number, so that a cycle reads the same however it was
	// found.
	low := slices.Index(members, slices.Min(members))
	members = slices.Concat(members[low:], members[:low])
	names := numbers(append(slices.Clone(members), members[0]))
	text := "each must follow the next: " + strings.ReplaceAll(names, " ", " -> ")
	for _, n := range members {
		p.settled[n], p.waits[n] = true, &Obstacle{Text: text}
	}
	p.notices = append(p.notices, Notice{Key: "cycle:" + names, Text: "Ready pull requests wait for each other: " + strings.ReplaceAll(names, " ", " -> ")})
}

// edges lists what each of the given pull requests must follow among them.
// Migration order gives way to the others: in one batch all migrations reach
// main together, so there it costs nothing.
func (p *planner) edges(among []int, stamps map[int][]string) map[int][]int {
	before := map[int][]int{}
	for _, n := range among {
		before[n] = slices.DeleteFunc(p.hard(n), func(first int) bool { return !slices.Contains(among, first) })
	}
	var follows func(n, first int) bool
	follows = func(n, first int) bool {
		return slices.ContainsFunc(before[n], func(m int) bool { return m == first || follows(m, first) })
	}
	stamped := slices.DeleteFunc(slices.Clone(among), func(n int) bool { return len(stamps[n]) == 0 })
	slices.SortStableFunc(stamped, func(a, b int) int { return strings.Compare(stamps[a][0], stamps[b][0]) })
	for i, older := range stamped {
		for _, newer := range stamped[i+1:] {
			if stamps[older][0] != stamps[newer][0] && !follows(older, newer) && !slices.Contains(before[newer], older) {
				before[newer] = append(before[newer], older)
			}
		}
	}
	return before
}

// sorted puts each number after those it must follow, the lowest first where
// there is a choice. before has no cycle.
func sorted(among []int, before map[int][]int) []int {
	left := slices.Sorted(slices.Values(among))
	var order []int
	for len(left) > 0 {
		i := slices.IndexFunc(left, func(n int) bool {
			return !slices.ContainsFunc(before[n], func(first int) bool { return slices.Contains(left, first) })
		})
		order = append(order, left[i])
		left = slices.Delete(left, i, i+1)
	}
	return order
}

// batch takes the first of the order, when it wants to be alone, or everything
// up to what must follow one that does. New pull requests get higher numbers,
// so one that wants to be alone is not overtaken for ever.
func (p *planner) batch(plan Plan) []int {
	if len(plan.Order) > 0 && p.open[plan.Order[0]].Mark.Alone {
		return plan.Order[:1]
	}
	var batch []int
	for _, n := range plan.Order {
		if !p.open[n].Mark.Alone && !slices.ContainsFunc(plan.Before[n], func(first int) bool { return !slices.Contains(batch, first) }) {
			batch = append(batch, n)
		}
	}
	return batch
}

// behind names the open pull requests whose migration is older than one that
// is about to go in.
func behind(all []int, stamps map[int][]string, order []int) []string {
	newest, by := "", 0
	for _, n := range order {
		if len(stamps[n]) > 0 && slices.Max(stamps[n]) > newest {
			newest, by = slices.Max(stamps[n]), n
		}
	}
	var texts []string
	for _, n := range all {
		if len(stamps[n]) > 0 && stamps[n][0] < newest && !slices.Contains(order, n) {
			texts = append(texts, fmt.Sprintf("#%d has migration %s, older than one in #%d: it needs a new timestamp once #%d is in main", n, stamps[n][0], by, by))
		}
	}
	return texts
}
