package mergequeue

import (
	"slices"
	"testing"
	"time"
)

// The search ends for every pair of bad ones, merges the rest, and never runs
// one batch twice in a row unless it holds a single pull request.
func TestState_SearchEnds(t *testing.T) {
	const size = 9
	for first := 1; first <= size; first++ {
		for second := first; second <= size; second++ {
			open := map[int]*Candidate{}
			for n := 1; n <= size; n++ {
				candidate(open, n)
			}
			s, err := loadState(t.TempDir() + "/none")
			if err != nil {
				t.Fatal(err)
			}
			batches, out := 0, []int{}
			now := time.Unix(0, 0)
			var last []int
			for {
				p := plan(open, nil)
				for key := range s.obstacles() {
					for n, c := range open {
						if c.member().key() == key {
							p.Order = slices.DeleteFunc(p.Order, func(m int) bool { return m == n })
							p.Batch = p.Order
						}
					}
				}
				numbersNow := s.next(p)
				if len(numbersNow) == 0 {
					now = now.Add(stallWait)
					if s.letOut(now) {
						continue
					}
					break
				}
				if batches++; batches > 24 {
					t.Fatalf("bad %d and %d: no end", first, second)
				}
				if len(numbersNow) > 1 && slices.Equal(numbersNow, last) {
					t.Fatalf("bad %d and %d: %v twice in a row", first, second, last)
				}
				last = slices.Clone(numbersNow)
				var batch []Member
				for _, n := range numbersNow {
					batch = append(batch, open[n].member())
				}
				if slices.Contains(numbersNow, first) || slices.Contains(numbersNow, second) {
					if fault, _, _ := s.failed(batch, 1, "Lint", now); fault != nil {
						out = append(out, fault.PR)
						delete(open, fault.PR)
					}
					continue
				}
				s.merged(batch)
				for _, n := range numbersNow {
					delete(open, n)
				}
			}
			for _, park := range s.Parked {
				if !park.Out {
					out = append(out, park.PR)
				}
			}
			slices.Sort(out)
			if want := slices.Compact([]int{first, second}); !slices.Equal(out, want) {
				t.Errorf("bad %v, found %v", want, out)
			}
		}
	}
}

// A failure in the company of the one at fault is no evidence.
func TestState_CompanyIsNoEvidence(t *testing.T) {
	s, err := loadState(t.TempDir() + "/none")
	if err != nil {
		t.Fatal(err)
	}
	bad, good := Member{PR: 1, Head: "a"}, Member{PR: 2, Head: "b"}
	now := time.Unix(0, 0)
	s.failed([]Member{bad, good}, 1, "Lint", now)
	for i, m := range []Member{bad, good, bad} {
		fault, aside, goOn := s.failed([]Member{m}, 2+i, "Lint", now)
		if last := i == 2; (fault != nil) != last || goOn != last || aside != nil {
			t.Errorf("failure %d: %+v, %v, %v", i, fault, aside, goOn)
		}
	}
	// It is marked again and fails again: that is still one pull request.
	bad.MarkedAt = now.Add(time.Hour)
	s.failed([]Member{bad}, 5, "Lint", now)
	if fault, aside, _ := s.failed([]Member{bad}, 6, "Lint", now); fault == nil || aside != nil {
		t.Errorf("%+v, %v", fault, aside)
	}
}

// A dry run that fails says nothing about the batch, so it takes no try from it.
func TestState_NotStarted(t *testing.T) {
	s, err := loadState(t.TempDir() + "/none")
	if err != nil {
		t.Fatal(err)
	}
	now, notices := time.Unix(0, 0), 0
	for range 3 * stallsInAll {
		now = now.Add(stallWait)
		if !s.mayTry("k", now) {
			t.Fatal("it gave up")
		}
		if s.notStarted("k", "no network", now) != nil {
			notices++
		}
		if s.Stall.Unstarted >= stallsInARow && s.mayTry("k", now) {
			t.Fatal("it does not wait")
		}
	}
	if notices != 1 {
		t.Errorf("%d notices", notices)
	}
	if n := s.stalled([]Member{{PR: 1}}, true, "k", "late", now); n != nil || !s.mayTry("k", now) {
		t.Errorf("the first real try counts as the last: %v", n)
	}
}
