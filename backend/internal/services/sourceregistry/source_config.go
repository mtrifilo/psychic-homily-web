// Package sourceregistry manages the polymorphic source-config registry that
// drives the Catalog Refresh stale-first refresh loop (PSY-1149). It tracks an
// external source per catalog entity (venue calendar / label roster) and the
// staleness signal (LastRefreshedAt) the loop orders by. It is intentionally
// independent of the legacy venue extraction pipeline (PSY-1158); the /ingest
// skill is the executor and stamps refreshes via RecordRefresh.
package sourceregistry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/db"
	adminm "psychic-homily-backend/internal/models/admin"
)

// Bounds on the fetch recipe and failure reason, enforced here rather than by
// CHECK constraints. The ph CLI (cli/src/commands/sources.ts) mirrors the
// kind shape and the three size bounds so it can refuse before sending:
// change both together.
const (
	// MaxFetchKindLength is the longest fetch_kind accepted, in bytes.
	MaxFetchKindLength = 64
	// MaxFetchConfigBytes is the largest fetch_config accepted, measured both
	// on the JSON as sent and on the JSON as stored.
	MaxFetchConfigBytes = 16 * 1024
	// MaxFetchConfigNumberExponent bounds the exponent of any number in
	// fetch_config. Postgres stores jsonb numbers as numeric and renders them
	// in full, so 1e-16000 is 7 bytes in and 16 KB out on every read, and
	// 1e-20000 is refused outright.
	MaxFetchConfigNumberExponent = 64
	// MaxFailureReasonLength is the longest failure reason accepted, in
	// characters, after surrounding whitespace is trimmed.
	MaxFailureReasonLength = 1000
)

// fetchKindPattern is the only rule on fetch_kind. No list of known kinds is
// kept, here or in the CLI: any kind of this shape is accepted.
var fetchKindPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)

// ErrInvalidInput marks a request the caller must change before retrying, as
// opposed to a storage failure.
var ErrInvalidInput = errors.New("invalid input")

// ErrSourceNotFound marks a write to an entity with no registered source.
var ErrSourceNotFound = errors.New("source config not found")

// SourceConfigService manages source-config registry rows.
type SourceConfigService struct {
	db *gorm.DB
}

// NewSourceConfigService creates a new source config service.
func NewSourceConfigService(database *gorm.DB) *SourceConfigService {
	if database == nil {
		database = db.GetDB()
	}
	return &SourceConfigService{db: database}
}

func isValidEntityType(entityType string) bool {
	return entityType == adminm.SourceEntityVenue || entityType == adminm.SourceEntityLabel
}

// GetByEntity returns the source config for an entity, or nil if not registered.
func (s *SourceConfigService) GetByEntity(entityType string, entityID uint) (*adminm.SourceConfig, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var cfg adminm.SourceConfig
	err := s.db.Where("entity_type = ? AND entity_id = ?", entityType, entityID).First(&cfg).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get source config: %w", err)
	}

	return &cfg, nil
}

// IsRegistered reports whether a source is registered for the entity: a row
// exists for it, whatever its URL or refresh state. One probe on the
// (entity_type, entity_id) unique index. A package function rather than a
// method so read paths in other services can ask with their own handle.
func IsRegistered(database *gorm.DB, entityType string, entityID uint) (bool, error) {
	var registered bool
	err := database.Raw(
		`SELECT EXISTS (SELECT 1 FROM source_configs WHERE entity_type = ? AND entity_id = ?)`,
		entityType, entityID,
	).Scan(&registered).Error
	if err != nil {
		return false, fmt.Errorf("failed to check source registration: %w", err)
	}
	return registered, nil
}

// CreateOrUpdate upserts a source config keyed by (entity_type, entity_id),
// updating the source URL when the row already exists. The conflict update
// names only source_url, so re-registering a source never touches its fetch
// recipe, failure state or refresh stamps.
func (s *SourceConfigService) CreateOrUpdate(cfg *adminm.SourceConfig) (*adminm.SourceConfig, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if cfg.EntityID == 0 {
		return nil, fmt.Errorf("entity_id is required")
	}
	if !isValidEntityType(cfg.EntityType) {
		return nil, fmt.Errorf("invalid entity_type %q", cfg.EntityType)
	}

	result := s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "entity_type"}, {Name: "entity_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"source_url", "updated_at"}),
	}).Create(cfg)

	if result.Error != nil {
		return nil, fmt.Errorf("failed to upsert source config: %w", result.Error)
	}

	return s.GetByEntity(cfg.EntityType, cfg.EntityID)
}

// RecordRefresh stamps a successful refresh: sets last_refreshed_at to now,
// resets consecutive_failures, clears last_failure_reason, and updates the
// content hash when provided.
// Errors if the entity has no registered source config.
func (s *SourceConfigService) RecordRefresh(entityType string, entityID uint, contentHash *string) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	now := time.Now()
	updates := map[string]interface{}{
		"last_refreshed_at":    now,
		"consecutive_failures": 0,
		"last_failure_reason":  nil,
		"updated_at":           now,
	}
	if contentHash != nil {
		updates["last_content_hash"] = contentHash
	}

	result := s.db.Model(&adminm.SourceConfig{}).
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		Updates(updates)

	if result.Error != nil {
		return fmt.Errorf("failed to record refresh: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w for %s %d", ErrSourceNotFound, entityType, entityID)
	}

	return nil
}

// IncrementFailures increments the consecutive_failures counter after a failed
// refresh and stores reason as last_failure_reason. The stored reason always
// belongs to the latest failure: a nil or blank reason clears an older one
// rather than leaving it to describe a failure it did not cause. Errors if the
// entity has no registered source config.
func (s *SourceConfigService) IncrementFailures(entityType string, entityID uint, reason *string) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	normalized, err := normalizeFailureReason(reason)
	if err != nil {
		return err
	}

	result := s.db.Model(&adminm.SourceConfig{}).
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		Updates(map[string]interface{}{
			"consecutive_failures": gorm.Expr("consecutive_failures + 1"),
			"last_failure_reason":  normalized,
			"updated_at":           time.Now(),
		})

	if result.Error != nil {
		return fmt.Errorf("failed to increment failures: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w for %s %d", ErrSourceNotFound, entityType, entityID)
	}

	return nil
}

// SetRecipe replaces the fetch recipe of a registered source: fetch_kind,
// fetch_config (nil or JSON null stores NULL) and recipe_checked_at, which is
// stamped now on every write because writing a recipe is confirming it.
// Errors wrapping ErrInvalidInput for a malformed kind or config, and errors
// if the entity has no registered source config.
func (s *SourceConfigService) SetRecipe(entityType string, entityID uint, kind string, config *json.RawMessage) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}
	if err := validateFetchKind(kind); err != nil {
		return err
	}
	stored, err := normalizeFetchConfig(config)
	if err != nil {
		return err
	}

	// The SQL logger prints a failed or slow statement with its values filled
	// in, which would put the config in the logs; this statement runs with it
	// silenced, and callers log the returned error, which never quotes it.
	quiet := s.db.Session(&gorm.Session{Logger: s.db.Logger.LogMode(gormlogger.Silent)})
	now := time.Now()
	result := quiet.Model(&adminm.SourceConfig{}).
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		Updates(map[string]interface{}{
			"fetch_kind":        kind,
			"fetch_config":      stored,
			"recipe_checked_at": now,
			"updated_at":        now,
		})

	if result.Error != nil {
		return fmt.Errorf("failed to set fetch recipe: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w for %s %d", ErrSourceNotFound, entityType, entityID)
	}

	return nil
}

func validateFetchKind(kind string) error {
	if len(kind) > MaxFetchKindLength {
		return fmt.Errorf("%w: fetch_kind is longer than %d characters", ErrInvalidInput, MaxFetchKindLength)
	}
	if !fetchKindPattern.MatchString(kind) {
		return fmt.Errorf("%w: fetch_kind must be non-empty and use only a-z, 0-9, _ and -", ErrInvalidInput)
	}
	return nil
}

// normalizeFetchConfig returns the config to store, or nil for NULL. Its
// errors never quote the config, which may hold a value that should not reach
// logs.
//
// What is stored is the config re-encoded from Go's decoding of it, not the
// bytes as sent, because Go's decoder accepts some input Postgres jsonb
// refuses: a lone surrogate escape decodes to U+FFFD and is stored as that.
// The rest of what jsonb refuses or blows up on is rejected: NUL in any key or
// string, and numbers whose exponent is beyond MaxFetchConfigNumberExponent.
// Numbers keep their exact digits (UseNumber). The re-encoding can be longer
// than the input (U+2028 and U+2029 are always escaped), so the size bound is
// checked again on what will be stored.
func normalizeFetchConfig(config *json.RawMessage) (*json.RawMessage, error) {
	if config == nil {
		return nil, nil
	}
	if len(*config) > MaxFetchConfigBytes {
		return nil, fmt.Errorf("%w: fetch_config is larger than %d bytes", ErrInvalidInput, MaxFetchConfigBytes)
	}
	trimmed := bytes.TrimSpace(*config)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if !utf8.Valid(trimmed) {
		return nil, fmt.Errorf("%w: fetch_config is not valid UTF-8", ErrInvalidInput)
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var object map[string]any
	if trimmed[0] != '{' || decoder.Decode(&object) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return nil, fmt.Errorf("%w: fetch_config must be a JSON object", ErrInvalidInput)
	}
	if err := checkConfigValue(object); err != nil {
		return nil, err
	}

	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(object); err != nil {
		return nil, fmt.Errorf("failed to encode fetch_config: %w", err)
	}
	stored := json.RawMessage(bytes.TrimSpace(encoded.Bytes()))
	if len(stored) > MaxFetchConfigBytes {
		return nil, fmt.Errorf("%w: fetch_config is larger than %d bytes once encoded", ErrInvalidInput, MaxFetchConfigBytes)
	}
	return &stored, nil
}

// checkConfigValue walks a decoded JSON value and rejects what Postgres jsonb
// refuses or renders out of proportion to its input: NUL in a key or string,
// and a number whose exponent is beyond MaxFetchConfigNumberExponent.
func checkConfigValue(value any) error {
	switch v := value.(type) {
	case string:
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("%w: fetch_config must not contain a NUL character", ErrInvalidInput)
		}
	case json.Number:
		if !numberExponentInBounds(string(v)) {
			return fmt.Errorf("%w: fetch_config numbers must have an exponent between -%d and %d",
				ErrInvalidInput, MaxFetchConfigNumberExponent, MaxFetchConfigNumberExponent)
		}
	case map[string]any:
		for key, child := range v {
			if strings.ContainsRune(key, 0) {
				return fmt.Errorf("%w: fetch_config must not contain a NUL character", ErrInvalidInput)
			}
			if err := checkConfigValue(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range v {
			if err := checkConfigValue(child); err != nil {
				return err
			}
		}
	}
	return nil
}

// numberExponentInBounds reports whether a JSON number literal has no
// exponent, or one within MaxFetchConfigNumberExponent either way.
func numberExponentInBounds(literal string) bool {
	at := strings.IndexAny(literal, "eE")
	if at < 0 {
		return true
	}
	exponent, err := strconv.Atoi(literal[at+1:])
	if err != nil {
		return false
	}
	return exponent >= -MaxFetchConfigNumberExponent && exponent <= MaxFetchConfigNumberExponent
}

// normalizeFailureReason trims the reason and returns nil for a blank one.
func normalizeFailureReason(reason *string) (*string, error) {
	if reason == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*reason)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > MaxFailureReasonLength {
		return nil, fmt.Errorf("%w: reason is longer than %d characters", ErrInvalidInput, MaxFailureReasonLength)
	}
	if strings.ContainsRune(trimmed, 0) {
		return nil, fmt.Errorf("%w: reason must not contain a NUL character", ErrInvalidInput)
	}
	return &trimmed, nil
}

// ListStale returns source configs ordered stalest-first (never-refreshed rows
// first, then oldest last_refreshed_at). When maxFailures > 0, rows at or over
// that failure count are excluded (circuit-broken sources). When limit > 0, the
// result is capped to that many rows.
func (s *SourceConfigService) ListStale(limit, maxFailures int) ([]adminm.SourceConfig, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	q := s.db.Model(&adminm.SourceConfig{}).Order("last_refreshed_at ASC NULLS FIRST")
	if maxFailures > 0 {
		q = q.Where("consecutive_failures < ?", maxFailures)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}

	var configs []adminm.SourceConfig
	if err := q.Find(&configs).Error; err != nil {
		return nil, fmt.Errorf("failed to list stale source configs: %w", err)
	}

	return configs, nil
}
