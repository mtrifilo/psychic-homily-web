package mergequeue

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"psychic-homily-backend/internal/launchagent"
)

const (
	// A batch that ends for a reason that is no pull request's fault is tried
	// by this many runs in a row. One that cannot be split or passed over is
	// then tried once an hour, and then no more until it or main changes.
	stallsInARow = 3
	stallsInAll  = 8
	stallWait    = time.Hour
	parksInAll   = 2
	noVerdict    = "its batch got no verdict, also alone: "
	skipsTold    = 6
	// noticeMemory is how long a notice that was given is remembered.
	noticeMemory = 30 * 24 * time.Hour
)

// State is what one run leaves for the next.
//
// When a batch fails its checks, its members are Suspects, and the first half
// of them goes next. That half merges, and then the rest is known to fail on
// the new main; or it fails, and is the smaller set of suspects. So the search
// ends at one pull request that failed with nothing else in its batch, after
// about log2 of the batch's size, and everything that passes is merged on the
// way. If the cause is a combination, the later of the two is found, because
// the earlier one is in main by then.
type State struct {
	Suspects []Member `json:"suspects,omitempty"`
	// WentIn are the members of the failed batch that have merged since.
	WentIn []int `json:"went_in,omitempty"`
	// Failures counts, by Member.key, how often a mark failed alone. A failure
	// in company is no evidence against it.
	Failures map[string]int `json:"failures,omitempty"`
	// Blamed is the pull request that last lost its mark over its checks, until
	// a batch merges. Meanwhile there is no proof that the checks can pass at
	// all, so another one found is parked and keeps its mark.
	Blamed int `json:"blamed,omitempty"`
	// Owed are faults whose mark is still to be taken away, by Member.key. They
	// are saved before GitHub is asked, so a lost call loses none.
	Owed map[string]Fault `json:"owed,omitempty"`
	// Parked are the marks that could not go in on their own, though nothing
	// shows that they are at fault, by Member.key.
	Parked map[string]Park `json:"parked,omitempty"`
	// Unsure is a batch of which nobody knows whether it merged.
	Unsure *Unsure `json:"unsure,omitempty"`
	// Block is what keeps everything from merging, and since when.
	Block Block `json:"block"`
	// Merging are the members of the batch that merge-batch.sh runs for. If
	// the run died, they show that the script may still be going.
	Merging []int `json:"merging,omitempty"`
	// Skipped are the marks that merge-batch.sh last left out though the plan
	// had them, by Member.key.
	Skipped map[string]Skip      `json:"skipped,omitempty"`
	Stall   Stall                `json:"stall"`
	Told    map[string]time.Time `json:"told,omitempty"`
	// Unposted are notices that could not be posted yet.
	Unposted []Unposted `json:"unposted,omitempty"`
	// LastRun and LastNews are for the status.
	LastRun  time.Time `json:"last_run"`
	LastNews string    `json:"last_news,omitempty"`
}

// Park keeps a mark out of the batches. It says nothing about fault: a time
// limit, an outage or broken checks can be the reason. So the next merge, or
// some time with nothing else to try, lets it out, but only once.
type Park struct {
	PR     int       `json:"pr"`
	Reason string    `json:"reason"`
	Times  int       `json:"times"`
	Since  time.Time `json:"since"`
	Out    bool      `json:"out,omitempty"` // let out again
}

// Unsure is a batch whose merge began while origin stopped answering.
type Unsure struct {
	BatchPR int      `json:"batch_pr"`
	Members []Member `json:"members"`
}

// Block is a reason why nothing merges that ends without a person, or should.
type Block struct {
	Key   string    `json:"key,omitempty"`
	Since time.Time `json:"since"`
}

// Unposted is a notice with the time it was due.
type Unposted struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Skip counts how many times one mark was left out.
type Skip struct {
	PR     int    `json:"pr"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Stall counts how often one batch on one main ended with nobody at fault.
type Stall struct {
	Key   string    `json:"key,omitempty"`
	Count int       `json:"count,omitempty"`
	Last  time.Time `json:"last"`
	Why   string    `json:"why,omitempty"`
	// Unstarted counts how often merge-batch.sh did not even begin.
	Unstarted int `json:"unstarted,omitempty"`
}

func loadState(path string) (*State, error) {
	s := &State{}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, s); err != nil {
			return nil, fmt.Errorf("%s is damaged; move it away and the queue starts afresh: %w", path, err)
		}
	}
	if s.Failures == nil {
		s.Failures = map[string]int{}
	}
	if s.Owed == nil {
		s.Owed = map[string]Fault{}
	}
	if s.Parked == nil {
		s.Parked = map[string]Park{}
	}
	if s.Skipped == nil {
		s.Skipped = map[string]Skip{}
	}
	if s.Told == nil {
		s.Told = map[string]time.Time{}
	}
	return s, nil
}

func (s *State) save(path string) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return launchagent.ReplaceFile(path, raw, 0o600)
}

// forget drops what is known about marks that are gone. What is owed stays: the
// mark can be gone because GitHub took the call and its answer was lost.
func (s *State) forget(ready []PR) {
	gone := func(key string) bool {
		return !slices.ContainsFunc(ready, func(p PR) bool { return p.member().key() == key })
	}
	maps.DeleteFunc(s.Failures, func(key string, _ int) bool { return gone(key) })
	maps.DeleteFunc(s.Parked, func(key string, _ Park) bool { return gone(key) })
	maps.DeleteFunc(s.Skipped, func(key string, _ Skip) bool { return gone(key) })
	if slices.ContainsFunc(s.Suspects, func(m Member) bool { return gone(m.key()) }) {
		s.clearSuspects()
	}
}

func (s *State) clearSuspects() { s.Suspects, s.WentIn = nil, nil }

// next picks the batch: the plan's own, or half of the suspects while a search
// is on. The search is dropped when a suspect cannot go in any more, or must
// now follow a pull request that is none.
func (s *State) next(plan Plan) []int {
	if len(s.Suspects) == 0 {
		return plan.Batch
	}
	suspect := func(n int) bool {
		return slices.ContainsFunc(s.Suspects, func(m Member) bool { return m.PR == n })
	}
	var order []int
	for _, n := range plan.Order {
		if !suspect(n) {
			continue
		}
		order = append(order, n)
		if slices.ContainsFunc(plan.Before[n], func(first int) bool { return !suspect(first) }) {
			order = nil
			break
		}
	}
	if len(order) != len(s.Suspects) {
		s.clearSuspects()
		return plan.Batch
	}
	return order[:max(1, len(order)/2)]
}

// merged records a batch that went in. It shows that checks can pass, so the
// parked ones get another try.
func (s *State) merged(batch []Member) {
	if len(s.Suspects) > 0 {
		for _, m := range batch {
			s.WentIn = append(s.WentIn, m.PR)
		}
		s.Suspects = slices.DeleteFunc(s.Suspects, func(m Member) bool { return slices.Contains(batch, m) })
		if len(s.Suspects) == 0 {
			s.clearSuspects()
		}
	}
	s.Blamed, s.Stall = 0, Stall{}
	for key, park := range s.Parked {
		park.Out = park.Times < parksInAll
		s.Parked[key] = park
	}
}

// obstacles gives the parked ones, by Member.key.
func (s *State) obstacles() map[string]Obstacle {
	found := map[string]Obstacle{}
	for key, park := range s.Parked {
		if !park.Out {
			found[key] = Obstacle{Text: "it is put aside: " + park.Reason}
		}
	}
	return found
}

// park puts a mark aside and returns the notice for a person.
func (s *State) park(m Member, reason string, now time.Time) *Notice {
	s.clearSuspects()
	s.Stall = Stall{}
	park := Park{PR: m.PR, Reason: reason, Times: s.Parked[m.key()].Times + 1, Since: now}
	s.Parked[m.key()] = park
	next := "It is tried again after the next merge, or in an hour when nothing else is ready"
	if park.Times >= parksInAll {
		next = fmt.Sprintf("It stays out until someone pushes to it, or runs not-ready %d and then ready %d --head <reviewed sha>", m.PR, m.PR)
	}
	return &Notice{Key: fmt.Sprintf("park:%d:%s", park.Times, m.key()), Text: fmt.Sprintf("#%d is put aside: %s. %s", m.PR, reason, next)}
}

// letOut frees one parked mark for a try when nothing else is there to show
// that checks work again.
func (s *State) letOut(now time.Time) bool {
	for _, key := range slices.Sorted(maps.Keys(s.Parked)) {
		if park := s.Parked[key]; !park.Out && park.Times < parksInAll && now.Sub(park.Since) >= stallWait {
			park.Out = true
			s.Parked[key] = park
			return true
		}
	}
	return false
}

// blockedFor says whether one reason has kept everything from merging for
// longer than the limit.
func (s *State) blockedFor(key string, limit time.Duration, now time.Time) bool {
	if s.Block.Key != key {
		s.Block = Block{Key: key, Since: now}
	}
	return now.Sub(s.Block.Since) >= limit
}

// failed records a batch whose checks failed. It returns the pull request at
// fault, if this shows it, or the notice for one that was put aside, and
// whether to go on in this run.
//
// One is at fault only after it failed alone twice. The next run tries it again
// and not this one, so a short outage passes in between.
func (s *State) failed(batch []Member, batchPR int, checks string, now time.Time) (fault *Fault, aside *Notice, goOn bool) {
	if len(batch) > 1 {
		s.Suspects = batch
		return nil, nil, true
	}
	one := batch[0]
	s.Failures[one.key()]++
	if s.Failures[one.key()] < 2 {
		s.Suspects = batch
		return nil, nil, false
	}
	reason := fmt.Sprintf("checks failed on main with only this added (batch #%d: %s)", batchPR, clean(checks))
	if len(s.WentIn) > 0 {
		reason += fmt.Sprintf("; main then had %s from the same batch, so the cause can be the combination", numbers(s.WentIn))
	}
	s.clearSuspects()
	delete(s.Failures, one.key())
	if s.Blamed != 0 && s.Blamed != one.PR {
		return nil, s.park(one, "two pull requests in a row failed alone, so the checks themselves may be broken: "+reason, now), false
	}
	s.Blamed = one.PR
	return &Fault{PR: one.PR, Reason: reason}, nil, true
}

// skipped counts a mark that merge-batch.sh left out for a reason the plan does
// not know, and returns the notice that is due when that goes on for an hour.
func (s *State) skipped(m Member, reason string) *Notice {
	skip := Skip{PR: m.PR, Reason: reason, Count: s.Skipped[m.key()].Count + 1}
	s.Skipped[m.key()] = skip
	if skip.Count < skipsTold {
		return nil
	}
	return &Notice{Key: "skip:" + m.key(), Text: fmt.Sprintf("#%d is ready, but merge-batch.sh leaves it out every time: %s", m.PR, reason)}
}

func stallKey(batch []Member, main string) string {
	keys := []string{main}
	for _, m := range batch {
		keys = append(keys, m.key())
	}
	return strings.Join(keys, " ")
}

// mayTry says whether a batch that stalled before may be tried again now.
func (s *State) mayTry(key string, now time.Time) bool {
	switch {
	case s.Stall.Key != key:
		return true
	case s.Stall.Count >= stallsInAll:
		return false
	case max(s.Stall.Count, s.Stall.Unstarted) >= stallsInARow:
		return now.Sub(s.Stall.Last) >= stallWait
	}
	return true
}

// stalled counts a batch that ended with nobody at fault, and returns the
// notice that is due, if any. others says whether something could go in without
// this batch.
//
// One pull request can keep the checks from ever ending. So a batch that goes
// on like this is split as after a failure, and one that does it alone is
// parked while others can go in. Nobody loses a mark over it.
func (s *State) stalled(batch []Member, others bool, key, why string, now time.Time) *Notice {
	s.stallOn(key, now)
	s.Stall.Count, s.Stall.Unstarted, s.Stall.Why = s.Stall.Count+1, 0, why
	limit := stallsInARow
	switch searching := len(s.Suspects) > 0; {
	case searching && len(batch) > 1:
		limit = 1
	case searching:
		limit = 2
	}
	if s.Stall.Count >= limit && len(batch) > 1 {
		s.Suspects, s.Stall = batch, Stall{}
		return nil
	}
	if s.Stall.Count >= limit && others {
		return s.park(batch[0], noVerdict+why, now)
	}
	return s.stuck(key, why)
}

func (s *State) stallOn(key string, now time.Time) {
	if s.Stall.Key != key {
		s.Stall = Stall{Key: key}
	}
	s.Stall.Last = now
}

// stuck returns the notice for a batch that is tried less and less often.
func (s *State) stuck(key, why string) *Notice {
	switch s.Stall.Count {
	case stallsInARow:
		return &Notice{Key: "stall:" + key, Text: "The same batch ended without merging three times: " + why}
	case stallsInAll:
		return &Notice{Key: "stop:" + key, Text: "The queue gave up on a batch until it or main changes: " + why}
	}
	return nil
}

// notStarted counts a batch that merge-batch.sh did not even begin, which says
// nothing about its members. Asking again costs no checks, so it never stops.
func (s *State) notStarted(key, why string, now time.Time) *Notice {
	s.stallOn(key, now)
	s.Stall.Unstarted++
	if s.Stall.Unstarted != stallsInARow {
		return nil
	}
	return &Notice{Key: "unstarted:" + key, Text: "The same batch could not be started three times: " + why}
}

// tell reports whether a notice is new, and remembers it.
func (s *State) tell(key string, now time.Time) bool {
	maps.DeleteFunc(s.Told, func(_ string, given time.Time) bool { return now.Sub(given) > noticeMemory })
	if _, ok := s.Told[key]; ok {
		return false
	}
	s.Told[key] = now.UTC()
	return true
}
