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
	// mbRemovalLinksPerArtist allows one artist to lose links per this many
	// links the pass read.
	mbRemovalLinksPerArtist = 4
	// mbRemovalLogSample is how many dropped links a pass names in its log.
	mbRemovalLogSample = 20
)

// mbRemovalAllowance is how many artists may lose links in one pass, from how
// many artists' relations it read and how many links it either found or would
// remove. Memberships are history and rarely leave MusicBrainz, so drops at
// more artists than this more likely come from wrong answers than from many
// real removals, and the pass removes nothing.
//
// A pass over the allowance still moves its artists back in the order, so the
// same drops can be withheld again on the next rotation. An unlimited run
// reads every link and so allows more.
func mbRemovalAllowance(answers, links int) int {
	return max(mbRemovalAlwaysAllowed, min(answers/mbRemovalAnswersPerArtist, links/mbRemovalLinksPerArtist))
}

// artistsBehind counts the artists that account for the dropped links: it
// takes the artist on the most links, sets those links aside, and repeats. A
// band that loses all its members counts once. The extra lookups bring such a
// band's links into one pass, so counting links instead would withhold them on
// every rotation.
func artistsBehind(dropped []mbStoredLink) int {
	left := dropped
	artists := 0
	for len(left) > 0 {
		links := make(map[uint]int)
		most := left[0].Pair[0]
		for _, link := range left {
			for _, id := range link.Pair {
				links[id]++
				if links[id] > links[most] {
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
	// artists is how many artists account for dropped (see artistsBehind).
	// Over allowed, withheld is set and nothing is removed.
	artists, allowed int
	withheld         bool
	// linksRemoved counts links deleted, linksKept links that lost only this
	// job's fact because another source asserts them. A preview counts the
	// links it would have done that to.
	linksRemoved, linksKept int64
}

// sample names the first dropped links for the log.
func (r mbRemoval) sample() string {
	names := make([]string, 0, mbRemovalLogSample)
	for _, link := range r.dropped[:min(len(r.dropped), mbRemovalLogSample)] {
		names = append(names, fmt.Sprintf("%d-%d %s", link.Pair[0], link.Pair[1], link.RelType))
	}
	return strings.Join(names, ", ")
}

// removeDroppedMBLinks removes this job's fact from every stored link the
// answers show as dropped, both types in one transaction and under one
// allowance. found holds the pairs the pass found, by relationship type.
// removeStaleComputedFacts says what happens to a link another source also
// asserts. A preview works out the same result and writes nothing.
func (s *ArtistRelationshipService) removeDroppedMBLinks(found map[string]map[linkPair]struct{}, answers mbAnswers, runStart time.Time, preview bool) (mbRemoval, error) {
	var out mbRemoval
	err := s.db.Transaction(func(tx *gorm.DB) error {
		plans := make(map[string]computedFactPlan, len(mbRelationshipTypes))
		links := 0
		for _, relType := range mbRelationshipTypes {
			plan, err := planComputedFacts(tx, relType, catalogm.ConnectionFactSourceMusicBrainz, found[relType])
			if err != nil {
				return err
			}
			plan = plan.staleWhere(func(pair linkPair) bool { return answers.dropped(pair, relType) })
			plans[relType] = plan
			for _, pairs := range [][]linkPair{plan.staleLinks, plan.staleRows} {
				for _, pair := range pairs {
					out.dropped = append(out.dropped, mbStoredLink{Pair: pair, RelType: relType})
				}
			}
			links += len(found[relType])
		}
		links += len(out.dropped)
		out.artists = artistsBehind(out.dropped)
		out.allowed = mbRemovalAllowance(len(answers.byArtist), links)
		if out.artists > out.allowed {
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
