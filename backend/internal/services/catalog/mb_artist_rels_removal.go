package catalog

import (
	"fmt"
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
	// mbRemovalAlwaysAllowed is how many dropped links any pass may remove, so
	// that a pass that reads few links can remove one at all.
	mbRemovalAlwaysAllowed = 2
	// mbRemovalAnswersPerLink allows one removed link per this many artists
	// whose relations the pass read: 5 for a full nightly pass.
	mbRemovalAnswersPerLink = 50
	// mbRemovalShareDivisor bounds the removed share of the links a pass read:
	// one in four.
	mbRemovalShareDivisor = 4
)

// mbRemovalAllowance is the most links a pass may remove, from how many
// artists' relations it read and how many links it either found or would
// remove. Memberships are history and rarely leave MusicBrainz, so a pass over
// the allowance more likely read wrong answers than many real removals, and
// removes nothing.
func mbRemovalAllowance(answers, links int) int {
	return max(mbRemovalAlwaysAllowed, min(answers/mbRemovalAnswersPerLink, links/mbRemovalShareDivisor))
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
	dropped, allowed int
	// withheld is set when dropped is over allowed; nothing is then removed.
	withheld bool
	// linksRemoved counts links deleted, linksKept links that lost only this
	// job's fact because another source asserts them.
	linksRemoved, linksKept int64
}

// removeDroppedMBLinks removes this job's fact from every stored link the
// answers show as dropped, both types in one transaction and under one
// allowance. found holds the pairs the pass found, by relationship type.
// removeStaleComputedFacts says what happens to a link another source also
// asserts.
func (s *ArtistRelationshipService) removeDroppedMBLinks(found map[string]map[linkPair]struct{}, answers mbAnswers, runStart time.Time) (mbRemoval, error) {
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
			out.dropped += len(plan.staleLinks) + len(plan.staleRows)
			links += len(found[relType])
		}
		links += out.dropped
		out.allowed = mbRemovalAllowance(len(answers.byArtist), links)
		if out.dropped > out.allowed {
			out.withheld = true
			return nil
		}
		for _, relType := range mbRelationshipTypes {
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
