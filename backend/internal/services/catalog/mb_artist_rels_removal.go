package catalog

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// Removing the links MusicBrainz no longer lists. A pass judges a stored link
// only when it read the relations of both of its artists; a judged link that
// neither answer lists is dropped, and loses this job's fact.
//
// One artist's answer is not enough. MusicBrainz lists a relation on both
// artists' lookups, but names the other artist by its current id, while an id
// merged into another still answers lookups. The answer about an artist's
// peer therefore never names an artist stored here under a merged id; only
// that artist's own lookup says what its current id is.

const (
	// mbRemovalAlwaysAllowed is how many artists may lose links in any pass, so
	// that a pass that reads few links can remove one at all.
	mbRemovalAlwaysAllowed = 2
	// mbRemovalAnswersPerArtist allows one artist to lose links per this many
	// artists whose relations the pass read: 5 for a full nightly pass.
	mbRemovalAnswersPerArtist = 50
	// mbRemovalShareDivisor bounds the share of the artists behind the links
	// that may lose them: one in four.
	mbRemovalShareDivisor = 4
	// mbAllTypes names the share bound over both types in the log.
	mbAllTypes = "all_types"
	// mbRemovalLogBatch is how many links one log line names.
	mbRemovalLogBatch = 50
)

// The two bounds on a pass's removals, both in artists as artistsBehind counts
// them. Memberships are history and rarely leave MusicBrainz, so drops over
// either bound more likely come from wrong answers than from real removals,
// and the pass then removes nothing.
//
// Such a pass still moves its artists back in the order, so the same drops can
// be withheld again on the next rotation. An unlimited run reads every link
// and so allows more.

// mbRemovalAllowance is how many artists may lose links in a pass that read
// the relations of answers artists.
func mbRemovalAllowance(answers int) int {
	return max(mbRemovalAlwaysAllowed, answers/mbRemovalAnswersPerArtist)
}

// mbRemovalShareAllowance is how many artists may lose links when artistsRead
// account for every link the pass read, found or dropped. It applies to each
// type alone, because a pass can misread one type and the other type's links
// say nothing about that, and to both together, because mbRemovalAlwaysAllowed
// would otherwise be granted once per type.
func mbRemovalShareAllowance(artistsRead int) int {
	return max(mbRemovalAlwaysAllowed, artistsRead/mbRemovalShareDivisor)
}

// artistsBehind counts the artists that account for links: it takes the artist
// on the most links, sets those links aside, and repeats. A band that loses
// all its members counts once. The extra lookups bring such a band's links
// into one pass, so counting links instead would withhold them on every
// rotation.
func artistsBehind(links []mbStoredLink) int {
	left := links
	artists := 0
	for len(left) > 0 {
		count := make(map[uint]int)
		most := left[0].Pair[0]
		for _, link := range left {
			for _, id := range link.Pair {
				count[id]++
				// The smaller id wins a tie, so the result does not depend on
				// the order of links.
				if count[id] > count[most] || (count[id] == count[most] && id < most) {
					most = id
				}
			}
		}
		var rest []mbStoredLink
		for _, link := range left {
			if link.Pair[0] != most && link.Pair[1] != most {
				rest = append(rest, link)
			}
		}
		left = rest
		artists++
	}
	return artists
}

// mbStoredLink is one stored link that holds this job's fact.
type mbStoredLink struct {
	Pair    linkPair
	RelType string
}

// storedMBLinksByArtist returns every link this job's fact is on, under each
// of its two artists. Like the removal, it counts a computed link that no
// source asserts as this job's.
func (s *ArtistRelationshipService) storedMBLinksByArtist() (map[uint][]mbStoredLink, error) {
	byArtist := make(map[uint][]mbStoredLink)
	for _, relType := range mbRelationshipTypes {
		plan, err := planComputedFacts(s.db, relType, catalogm.ConnectionFactSourceMusicBrainz, nil)
		if err != nil {
			return nil, err
		}
		for _, pairs := range [][]linkPair{plan.staleLinks, plan.staleRows} {
			for _, pair := range pairs {
				link := mbStoredLink{Pair: pair, RelType: relType}
				byArtist[pair[0]] = append(byArtist[pair[0]], link)
				byArtist[pair[1]] = append(byArtist[pair[1]], link)
			}
		}
	}
	return byArtist, nil
}

// mbArtistAnswer is one artist's relations as this pass read them.
type mbArtistAnswer struct {
	storedMBID string
	// currentMBID is the id MusicBrainz answered with. It differs from
	// storedMBID when that id was merged into another.
	currentMBID string
	// listed holds the relations the answer lists.
	listed map[mbListedPeer]struct{}
}

type mbListedPeer struct {
	peerMBID, relType string
}

func (a mbArtistAnswer) lists(peer mbArtistAnswer, relType string) bool {
	_, stored := a.listed[mbListedPeer{peer.storedMBID, relType}]
	_, current := a.listed[mbListedPeer{peer.currentMBID, relType}]
	return stored || current
}

// mbAnswers is what one pass read. A lookup that failed, was not sent, or was
// answered "not found" adds no answer, which protects that artist's links.
type mbAnswers struct {
	byArtist map[uint]mbArtistAnswer
	// holders is which artists here stand for each MusicBrainz id: by the id
	// they are stored with, and by the current id of the ones that answered.
	holders map[string]map[uint]struct{}
}

func newMBAnswers(eligible []mbArtistRow) mbAnswers {
	a := mbAnswers{
		byArtist: make(map[uint]mbArtistAnswer),
		holders:  make(map[string]map[uint]struct{}, len(eligible)),
	}
	for _, row := range eligible {
		a.hold(row.MusicBrainzArtistID, row.ID)
	}
	return a
}

func (a mbAnswers) hold(mbid string, artistID uint) {
	if a.holders[mbid] == nil {
		a.holders[mbid] = make(map[uint]struct{}, 1)
	}
	a.holders[mbid][artistID] = struct{}{}
}

// add records row's answer. An answer that names no id counts as given for the
// id it was asked with.
func (a mbAnswers) add(row mbArtistRow, currentMBID string, intents []mbArtistEdgeIntent) {
	if currentMBID == "" {
		currentMBID = row.MusicBrainzArtistID
	}
	listed := make(map[mbListedPeer]struct{}, len(intents))
	for _, intent := range intents {
		listed[mbListedPeer{intent.PeerMBID, intent.RelType}] = struct{}{}
	}
	a.byArtist[row.ID] = mbArtistAnswer{
		storedMBID: row.MusicBrainzArtistID, currentMBID: currentMBID, listed: listed,
	}
	a.hold(currentMBID, row.ID)
}

// sharesID reports whether mbid stands for two or more artists here. Which of
// them a relation belongs to is then unknown.
func (a mbAnswers) sharesID(mbid string) bool { return len(a.holders[mbid]) > 1 }

// dropped reports whether the pass shows that MusicBrainz no longer lists the
// link: it read both artists' relations, neither artist shares an id with
// another artist here, and neither answer lists the other artist by its stored
// or its current id.
func (a mbAnswers) dropped(pair linkPair, relType string) bool {
	first, ok := a.byArtist[pair[0]]
	if !ok {
		return false
	}
	second, ok := a.byArtist[pair[1]]
	if !ok {
		return false
	}
	for _, mbid := range []string{first.storedMBID, first.currentMBID, second.storedMBID, second.currentMBID} {
		if a.sharesID(mbid) {
			return false
		}
	}
	return !first.lists(second, relType) && !second.lists(first, relType)
}

// mbRemoval is what the removal step of one pass did.
type mbRemoval struct {
	dropped []mbStoredLink
	// artists is how many artists account for dropped, allowed the most that
	// may (mbRemovalAllowance), and overShare the types, or mbAllTypes, over
	// their mbRemovalShareAllowance.
	artists, allowed int
	overShare        []string
	// withheld is set when either bound is passed; nothing is then removed.
	withheld bool
	// linksRemoved counts links deleted, linksKept links that lost only this
	// job's fact because another source asserts them. A preview counts the
	// links it would have done that to.
	linksRemoved, linksKept int64
}

// linkNames names the dropped links for the log, mbRemovalLogBatch to a line.
func (r mbRemoval) linkNames() []string {
	var lines []string
	for start := 0; start < len(r.dropped); start += mbRemovalLogBatch {
		batch := r.dropped[start:min(start+mbRemovalLogBatch, len(r.dropped))]
		names := make([]string, len(batch))
		for i, link := range batch {
			names[i] = fmt.Sprintf("%d-%d %s", link.Pair[0], link.Pair[1], link.RelType)
		}
		lines = append(lines, strings.Join(names, ", "))
	}
	return lines
}

// removeDroppedMBLinks removes this job's fact from every stored link the
// answers show as dropped, both types in one transaction. Over either removal
// bound it removes none. found holds the pairs the pass found, by relationship
// type. removeStaleComputedFacts says what happens to a link another source
// also asserts. A preview works out the same result and writes nothing.
func (s *ArtistRelationshipService) removeDroppedMBLinks(found map[string]map[linkPair]struct{}, answers mbAnswers, runStart time.Time, preview bool) (mbRemoval, error) {
	var out mbRemoval
	err := s.db.Transaction(func(tx *gorm.DB) error {
		plans := make(map[string]computedFactPlan, len(mbRelationshipTypes))
		checkShare := func(name string, dropped, read []mbStoredLink) {
			if artistsBehind(dropped) > mbRemovalShareAllowance(artistsBehind(read)) {
				out.overShare = append(out.overShare, name)
			}
		}
		var allRead []mbStoredLink
		for _, relType := range mbRelationshipTypes {
			plan, err := planComputedFacts(tx, relType, catalogm.ConnectionFactSourceMusicBrainz, found[relType])
			if err != nil {
				return err
			}
			plan = plan.staleWhere(func(pair linkPair) bool { return answers.dropped(pair, relType) })
			plans[relType] = plan
			var dropped []mbStoredLink
			for _, pairs := range [][]linkPair{plan.staleLinks, plan.staleRows} {
				for _, pair := range pairs {
					dropped = append(dropped, mbStoredLink{Pair: pair, RelType: relType})
				}
			}
			read := append([]mbStoredLink{}, dropped...)
			for pair := range found[relType] {
				read = append(read, mbStoredLink{Pair: pair, RelType: relType})
			}
			checkShare(relType, dropped, read)
			out.dropped = append(out.dropped, dropped...)
			allRead = append(allRead, read...)
		}
		checkShare(mbAllTypes, out.dropped, allRead)
		out.artists = artistsBehind(out.dropped)
		out.allowed = mbRemovalAllowance(len(answers.byArtist))
		if out.artists > out.allowed || len(out.overShare) > 0 {
			out.withheld = true
			return nil
		}
		for _, relType := range mbRelationshipTypes {
			if preview {
				out.linksRemoved += int64(len(plans[relType].staleLinks))
				out.linksKept += int64(len(plans[relType].staleRows))
				continue
			}
			removed, kept, err := removeStaleComputedFacts(tx, relType, catalogm.ConnectionFactSourceMusicBrainz, plans[relType], runStart)
			if err != nil {
				return err
			}
			out.linksRemoved += removed
			out.linksKept += kept
		}
		return nil
	})
	if err != nil {
		return mbRemoval{}, fmt.Errorf("remove dropped musicbrainz links: %w", err)
	}
	return out, nil
}
