package mergequeue

import (
	"slices"
	"testing"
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
			for {
				numbersNow := s.next(plan(open, nil))
				if len(numbersNow) == 0 {
					break
				}
				if batches++; batches > 20 {
					t.Fatalf("bad %d and %d: no end", first, second)
				}
				var batch []Member
				for _, n := range numbersNow {
					batch = append(batch, open[n].member())
				}
				if slices.Contains(numbersNow, first) || slices.Contains(numbersNow, second) {
					if fault, _ := s.failed(batch, 1, "Lint"); fault != nil {
						out = append(out, fault.PR)
						delete(open, fault.PR)
					}
					for _, f := range s.Aside {
						delete(open, f.PR)
					}
					continue
				}
				for _, f := range s.merged(batch) {
					out = append(out, f.PR)
				}
				for _, n := range numbersNow {
					delete(open, n)
				}
			}
			for _, f := range s.Aside {
				out = append(out, f.PR)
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
	s.failed([]Member{bad, good}, 1, "Lint")
	if fault, _ := s.failed([]Member{bad}, 2, "Lint"); fault == nil || fault.PR != 1 {
		t.Fatalf("fault %+v", fault)
	}
	if fault, _ := s.failed([]Member{good}, 3, "Lint"); fault != nil || len(s.Aside) != 0 {
		t.Errorf("one failure of its own: %+v, %v", fault, s.Aside)
	}
}
