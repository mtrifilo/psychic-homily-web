package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

// markStripper is the runes filter used to drop combining marks after NFKD
// decomposition. It's stateless and safe to share across calls.
//
// The transform.Chain wrapper that combines NFKD → markStripper → NFC is
// NOT shared, however — `chain` keeps mutable per-call state (link buffers
// + position counters), so two goroutines using one Chain instance would
// race. Two radio background loops (runFetchLoop + runReMatchLoop) plus
// admin-HTTP-triggered imports satisfy that scenario, so we construct a
// fresh chain on each normalizeName call. Construction is cheap (three
// transformer values + a small slice).
var markStripper = runes.Remove(runes.In(unicode.Mn))

// radioNormalizeNameExpr is the SQL function that mirrors normalizeName after
// the unaccent/lower step (PSY-1441). Callers bind the Go-normalized key as
// `?` so both sides of the equality use the same canonical form — including
// when the KG canonical name itself carries boundary punctuation (ADULT.).
const radioNormalizeNameExpr = "radio_normalize_name(%s) = ?"

func whereRadioNormalized(column string) string {
	return fmt.Sprintf(radioNormalizeNameExpr, column)
}

// normalizeName produces the canonical form used for radio-matching name
// lookups. The pipeline:
//
//  1. NFKD-decompose and strip combining marks  ("José" → "Jose")
//  2. lowercase                                 ("Jose" → "jose")
//  3. trim leading/trailing non-letter/-digit   ("the who!" → "the who")
//  4. collapse interior whitespace runs         ("the   who" → "the who")
//
// Interior punctuation is intentionally preserved so distinct names like
// "AC/DC" and "ACDC", or "The The" and "The", still compare unequal.
//
// The DB side mirrors steps 2–4 via `radio_normalize_name(col)` (migration
// 20260711140000), which wraps `immutable_unaccent(LOWER(col))` then applies
// the same boundary trim + whitespace collapse. Callers MUST compare with
// `whereRadioNormalized(col)` (or equivalent) — bare unaccent/LOWER misses
// punctuated canonical names (PSY-1441).
func normalizeName(s string) string {
	if s == "" {
		return ""
	}
	// Per-call chain — see markStripper comment for why this isn't shared.
	normalizer := transform.Chain(norm.NFKD, markStripper, norm.NFC)
	folded, _, err := transform.String(normalizer, s)
	if err != nil {
		// transform.String only errors when the chain itself errors; norm /
		// runes.Remove cannot fail on valid UTF-8, but if Go ever sees
		// invalid input we fall back to the original string so a partial
		// normalization never silently corrupts the lookup.
		folded = s
	}
	folded = strings.ToLower(folded)
	folded = strings.TrimFunc(folded, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})

	// Collapse interior whitespace runs into a single ASCII space. After
	// TrimFunc the boundaries are clean, so any whitespace seen here is
	// interior. Tabs / NBSP / multiple spaces all flatten to one ' '.
	if !needsWhitespaceNormalize(folded) {
		return folded
	}
	var b strings.Builder
	b.Grow(len(folded))
	prevSpace := false
	for _, r := range folded {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return b.String()
}

// needsWhitespaceNormalize reports whether the interior-collapse rewrite
// would change s. Two cases force a rewrite: any non-' ' whitespace rune
// (tab / NBSP / etc.) or two consecutive whitespace runes.
func needsWhitespaceNormalize(s string) bool {
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if r != ' ' || prevSpace {
				return true
			}
			prevSpace = true
			continue
		}
		prevSpace = false
	}
	return false
}

// RadioMatchingEngine handles matching radio plays to entities in our knowledge graph.
// It is provider-agnostic and runs after plays are imported.
type RadioMatchingEngine struct {
	db *gorm.DB
}

// NewRadioMatchingEngine creates a new matching engine.
func NewRadioMatchingEngine(db *gorm.DB) *RadioMatchingEngine {
	return &RadioMatchingEngine{db: db}
}

// MatchPlaysForEpisode runs the matching engine on all unmatched plays for an episode.
// Returns a MatchResult summarizing how many were matched.
func (m *RadioMatchingEngine) MatchPlaysForEpisode(episodeID uint) (*contracts.MatchResult, error) {
	if m.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var plays []catalogm.RadioPlay
	err := m.db.Where("episode_id = ?", episodeID).
		Where("artist_id IS NULL AND match_state = ?", catalogm.RadioPlayMatchStateUnmatched).
		Find(&plays).Error
	if err != nil {
		return nil, fmt.Errorf("loading unmatched plays: %w", err)
	}

	return m.matchPlays(plays)
}

// matchPlays runs the matcher over a pre-loaded slice of plays.
func (m *RadioMatchingEngine) matchPlays(plays []catalogm.RadioPlay) (*contracts.MatchResult, error) {
	result := &contracts.MatchResult{
		Total: len(plays),
	}

	for i := range plays {
		matched, persistErr := m.matchPlayWithErr(&plays[i])
		if matched {
			result.Matched++
		} else {
			result.Unmatched++
		}
		if persistErr != nil {
			result.PersistErrors++
		}
	}

	return result, nil
}

// MatchUnmatchedPlaysForArtistName rematches only unmatched plays whose
// artist_name normalizes to the given name (same predicate as matchArtist).
func (m *RadioMatchingEngine) MatchUnmatchedPlaysForArtistName(name string) (*contracts.MatchResult, error) {
	if m.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	normalized := normalizeName(name)
	if normalized == "" {
		return &contracts.MatchResult{}, nil
	}

	var plays []catalogm.RadioPlay
	err := scopePlaysForArtistRematch(m.db, "radio_plays", true).
		Where(whereRadioNormalized("artist_name"), normalized).
		Find(&plays).Error
	if err != nil {
		return nil, fmt.Errorf("loading unmatched plays for artist %q: %w", name, err)
	}

	return m.matchPlays(plays)
}

// MatchUnmatchedPlaysForLabelName rematches only unmatched plays whose
// label_name normalizes to the given name (same predicate as matchLabel).
func (m *RadioMatchingEngine) MatchUnmatchedPlaysForLabelName(name string) (*contracts.MatchResult, error) {
	if m.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	normalized := normalizeName(name)
	if normalized == "" {
		return &contracts.MatchResult{}, nil
	}

	var plays []catalogm.RadioPlay
	err := m.db.Where("label_id IS NULL AND label_name IS NOT NULL").
		Where(whereRadioNormalized("label_name"), normalized).
		Find(&plays).Error
	if err != nil {
		return nil, fmt.Errorf("loading unmatched plays for label %q: %w", name, err)
	}

	return m.matchPlays(plays)
}

// MatchAllUnmatched runs the matching engine on all unmatched plays in the database.
// A SQL bulk-link pass (MBID, exact name, alias) runs first for deterministic
// matches; collab strings and edge cases fall through to per-row Go matching.
// When force is false, plays previously marked no_match or ambiguous are skipped.
func (m *RadioMatchingEngine) MatchAllUnmatched(force bool) (*contracts.MatchResult, error) {
	if m.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if _, err := m.BulkLinkUnmatchedArtistPlays(context.Background()); err != nil {
		return nil, fmt.Errorf("bulk link unmatched plays: %w", err)
	}

	var plays []catalogm.RadioPlay
	err := scopePlaysForArtistRematch(m.db, "radio_plays", force).Find(&plays).Error
	if err != nil {
		return nil, fmt.Errorf("loading unmatched plays: %w", err)
	}

	return m.matchPlays(plays)
}

// matchPlay attempts to match a single play to entities in our knowledge graph.
// Returns true if at least the artist was matched. Updates the play record in
// the DB. A persist failure is reported as not-matched (the play is genuinely
// unmatched on disk) — use matchPlayWithErr when the caller needs to count
// persist failures separately (PSY-1119).
func (m *RadioMatchingEngine) matchPlay(play *catalogm.RadioPlay) bool {
	matched, _ := m.matchPlayWithErr(play)
	return matched
}

// matchPlayWithErr is the persist-error-aware form of matchPlay. It returns
// (artistMatched, persistErr). When the update fails, artistMatched is false
// (the match did not reach disk) AND persistErr is non-nil so the caller can
// distinguish "computed a match but couldn't save it" from "no match found" —
// a distinction that previously lived only in logs (PSY-1119, building on the
// PSY-814 fix that already stopped over-counting these as matched).
func (m *RadioMatchingEngine) matchPlayWithErr(play *catalogm.RadioPlay) (bool, error) {
	updates := make(map[string]interface{})

	outcome, artistID := m.resolveArtist(play.ArtistName, play.MusicBrainzArtistID)
	artistMatched := false
	switch outcome {
	case artistMatchFound:
		updates["artist_id"] = *artistID
		updates["match_state"] = catalogm.RadioPlayMatchStateMatched
		artistMatched = true
	case artistMatchAmbiguous:
		updates["match_state"] = catalogm.RadioPlayMatchStateAmbiguous
	default:
		updates["match_state"] = catalogm.RadioPlayMatchStateNoMatch
	}

	// 2. Match release, unless an admin chose the play's release: the matcher
	// never replaces or clears an admin link (setReleaseUnlessAdmin re-checks
	// that against the stored row).
	if !hasAdminRelease(play) {
		m.matchPlayRelease(play, artistMatched, artistID, updates)
	}

	// 3. Match label (exact name match)
	if labelID := m.matchLabel(play.LabelName); labelID != nil {
		updates["label_id"] = *labelID
	}

	if len(updates) > 0 {
		if err := m.db.Model(play).Updates(updates).Error; err != nil {
			// The match did not persist, so report the play as unmatched rather
			// than over-counting it; a swallowed error here left plays silently
			// unmatched in the DB while the caller recorded a match.
			slog.Error("radio match: failed to persist play match",
				"play_id", play.ID,
				"artist_name", play.ArtistName,
				"error", err)
			return false, err
		}
	}

	return artistMatched, nil
}

type artistMatchOutcome int

const (
	artistMatchNone artistMatchOutcome = iota
	artistMatchFound
	artistMatchAmbiguous
)

// resolveArtist matches an artist credit and reports whether the outcome is a
// link, an exhausted no-match, or an ambiguous collab billing (PSY-1366).
//
// A placeholder credit is a no-match before anything is looked up, its
// MusicBrainz id included: enrichment gives an artist its MusicBrainz id by
// name, so on a placeholder the id is no better evidence than the name.
func (m *RadioMatchingEngine) resolveArtist(name string, mbID *string) (artistMatchOutcome, *uint) {
	if IsPlaceholderArtistName(name) {
		return artistMatchNone, nil
	}

	if id := m.matchArtistByMBID(mbID); id != nil {
		return artistMatchFound, id
	}

	if id := m.matchArtistByNameOrAlias(name); id != nil {
		return artistMatchFound, id
	}

	parts := splitCollabArtistName(name)
	if len(parts) < 2 {
		return artistMatchNone, nil
	}

	var matched []uint
	for _, part := range parts {
		if id := m.matchArtistByNameOrAlias(part); id != nil {
			matched = appendUniqueUint(matched, *id)
		}
	}
	if len(matched) > 1 {
		return artistMatchAmbiguous, nil
	}
	if len(matched) == 1 {
		return artistMatchFound, &matched[0]
	}
	return artistMatchNone, nil
}

// matchArtistByNameOrAlias matches a single artist credit by exact normalized name
// or alias; a placeholder credit matches neither. Does not split collab strings.
// radioCatalogAnswersToSQL is the SQL form of this rule for the artist candidate
// ranking; the two change together.
func (m *RadioMatchingEngine) matchArtistByNameOrAlias(name string) *uint {
	normalized := normalizeName(name)
	if normalized == "" || IsPlaceholderArtistName(name) {
		return nil
	}

	var artist catalogm.Artist
	if err := m.db.Where(whereRadioNormalized("name"), normalized).First(&artist).Error; err == nil {
		return &artist.ID
	}

	var alias catalogm.ArtistAlias
	if err := m.db.Where(whereRadioNormalized("alias"), normalized).First(&alias).Error; err == nil {
		return &alias.ArtistID
	}

	return nil
}

// matchArtistByMBID links a play to an artist by MusicBrainz artist MBID (PSY-1354).
func (m *RadioMatchingEngine) matchArtistByMBID(mbID *string) *uint {
	if mbID == nil {
		return nil
	}
	mbid := strings.TrimSpace(*mbID)
	if mbid == "" || !utils.IsValidMBID(mbid) {
		return nil
	}

	var artist catalogm.Artist
	if err := m.db.Where("musicbrainz_artist_id = ?", mbid).First(&artist).Error; err == nil && !IsPlaceholderArtistName(artist.Name) {
		return &artist.ID
	}
	return nil
}

func appendUniqueUint(ids []uint, id uint) []uint {
	for _, existing := range ids {
		if existing == id {
			return ids
		}
	}
	return append(ids, id)
}

// matchRelease returns the release pickReleaseLink chooses for a play's album
// title, given the play's linked artist (nil when it has none) and its raw
// artist name. It never returns a release that is not credited to the linked
// artist.
func (m *RadioMatchingEngine) matchRelease(artistID *uint, artistName string, title *string, mbID *string) *uint {
	// Note: Releases table doesn't have a musicbrainz_id column yet.
	// When it exists, add MB ID matching here.

	if title == nil || *title == "" {
		return nil
	}
	titleKey := normalizeName(*title)
	if titleKey == "" {
		return nil
	}

	candidates, err := loadReleaseLinkCandidates(m.db, []string{titleKey})
	if err != nil {
		slog.Warn("radio match: release lookup failed", "error", err)
		return nil
	}
	if picked := pickReleaseLink(artistID, artistName, candidates[titleKey]); picked != nil {
		return &picked.ReleaseID
	}
	return nil
}

// matchPlayRelease adds the play's release_id and release_link_source changes
// to updates. The play's linked artist after this match is the one just
// resolved, else the artist_id it already carries (updates never clear
// artist_id). A play keeping a marked release gets no release update, so its
// source stays the writer that chose it. The changes go through
// setReleaseUnlessAdmin, so a play loaded before an admin linked it keeps the
// admin's release.
func (m *RadioMatchingEngine) matchPlayRelease(play *catalogm.RadioPlay, artistMatched bool, artistID *uint, updates map[string]interface{}) {
	linkedArtistID := play.ArtistID
	if artistMatched {
		linkedArtistID = artistID
	}
	releaseID := m.matchRelease(linkedArtistID, play.ArtistName, play.AlbumTitle, play.MusicBrainzReleaseID)
	switch {
	case releaseID != nil:
		if play.ReleaseID == nil || *play.ReleaseID != *releaseID || play.ReleaseLinkSource == nil {
			source := catalogm.RadioPlayReleaseLinkSourceMatcher
			setReleaseUnlessAdmin(updates, releaseID, &source)
		}
	case gainsArtist(play.ArtistID, artistMatched, artistID) && play.ReleaseID != nil && !m.releaseCreditsArtist(*play.ReleaseID, *artistID):
		// Giving a play a new artist never leaves it on a release credited to
		// someone else. A play keeping its artist is never cleared here: the
		// matcher only revokes a link when it changes the artist the link was
		// judged against, and re-judging existing links is the backfill's job.
		slog.Info("radio match: cleared release not credited to the newly linked artist",
			"play_id", play.ID, "release_id", *play.ReleaseID, "artist_id", *artistID)
		setReleaseUnlessAdmin(updates, nil, nil)
	}
}

// setReleaseUnlessAdmin adds release_id and release_link_source assignments
// to updates that keep the row's current values when, as the UPDATE reads the
// row, its release is admin-chosen. nil writes NULL.
func setReleaseUnlessAdmin(updates map[string]interface{}, releaseID *uint, source *string) {
	const rowHasAdminRelease = "release_id IS NOT NULL AND release_link_source = ?"
	admin := catalogm.RadioPlayReleaseLinkSourceAdmin
	updates["release_id"] = gorm.Expr("CASE WHEN "+rowHasAdminRelease+" THEN release_id ELSE CAST(? AS bigint) END", admin, releaseID)
	updates["release_link_source"] = gorm.Expr("CASE WHEN "+rowHasAdminRelease+" THEN release_link_source ELSE CAST(? AS text) END", admin, source)
}

// hasAdminRelease reports whether an admin chose the play's current release.
func hasAdminRelease(play *catalogm.RadioPlay) bool {
	return play.ReleaseID != nil && derefString(play.ReleaseLinkSource) == catalogm.RadioPlayReleaseLinkSourceAdmin
}

// gainsArtist reports whether this match links an artist the play does not
// already carry.
func gainsArtist(current *uint, matched bool, resolved *uint) bool {
	return matched && (current == nil || *current != *resolved)
}

// releaseCreditsArtist reports whether the release credits the artist (any
// role). A failed lookup reports true, so a read error never clears a link.
func (m *RadioMatchingEngine) releaseCreditsArtist(releaseID, artistID uint) bool {
	credits, err := loadReleaseCredits(m.db, []int64{int64(releaseID)})
	if err != nil {
		slog.Warn("radio match: release credit lookup failed", "release_id", releaseID, "error", err)
		return true
	}
	return releaseLinkCandidate{ReleaseID: releaseID, Credits: credits[releaseID]}.creditsArtist(artistID)
}

// matchLabel tries to match a label by exact name (case-insensitive).
func (m *RadioMatchingEngine) matchLabel(name *string) *uint {
	if name == nil || *name == "" {
		return nil
	}
	normalized := normalizeName(*name)
	if normalized == "" {
		return nil
	}

	var label catalogm.Label
	if err := m.db.Where(whereRadioNormalized("name"), normalized).First(&label).Error; err == nil {
		return &label.ID
	}

	return nil
}
